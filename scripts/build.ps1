[CmdletBinding()]
param(
    [switch]$SkipTests,
    [ValidateNotNullOrEmpty()][string]$Baseline,
    [ValidateNotNullOrEmpty()][string]$SigningThumbprint,
    [ValidateNotNullOrEmpty()][string]$TimestampServer
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$version = & python (Join-Path $PSScriptRoot 'release_version.py')
if ($LASTEXITCODE -or !$version) { throw 'Cannot read service version' }
$release = Join-Path $root "dist\SAP-GUI-Stable-v$version"
$signing = @{}
if ($TimestampServer -and !$SigningThumbprint) { throw 'TimestampServer requires SigningThumbprint' }
if ($SigningThumbprint) {
    if ($SkipTests) { throw 'Signed builds require tests' }
    if ($TimestampServer -and (![Uri]::IsWellFormedUriString($TimestampServer, 'Absolute') -or
        ([Uri]$TimestampServer).Scheme -notin 'http','https' -or ([Uri]$TimestampServer).UserInfo)) {
        throw 'Expected an HTTP or HTTPS timestamp server URL without credentials'
    }
    . (Join-Path $PSScriptRoot 'signing.ps1')
    $signing.Certificate = Get-ReleaseCertificate $SigningThumbprint
    $signing.TimestampServer = $TimestampServer
    $buildID = [guid]::NewGuid().ToString('N')
    $destination = Join-Path $root "dist\pending-$buildID"
    $release = Join-Path $destination "SAP-GUI-Stable-v$version"
}
$priorBaseline=$env:SAP_TEST_BASELINE
$priorArch = $env:GOARCH
$priorCgo = $env:CGO_ENABLED
function Invoke-CheckedGo {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw "Go failed ($LASTEXITCODE)" }
}
Push-Location $root
try {
    $env:CGO_ENABLED='0'
    $env:GOARCH='amd64'
    & python (Join-Path $PSScriptRoot 'walk_overlay.py')
    if ($LASTEXITCODE) { throw 'Walk overlay generation failed' }
    $overlay = '-modfile=' + (Join-Path $root 'build/walk-overlay/center.mod')
    foreach ($component in 'center','setup','bootstrap','sap-gui-stable') {
        $architectures = if ($component -in 'sap-gui-stable','center') { '386,amd64' } else { '386' }
        $info = @{ProductName='SAP GUI Stable';InternalName=$component;FileDescription="SAP GUI Stable $component"}
        $resource = @{RT_VERSION=@{'#1'=@{'0000'=@{info=@{'0409'=$info}}}}}
        if ($component -in 'center','setup','bootstrap') {
            $resource.RT_MANIFEST=@{'#1'=@{'0409'='app.manifest'}}
        }
        $json=Join-Path $root "cmd/$component/version-$([guid]::NewGuid()).json"
        try {
            [IO.File]::WriteAllText($json, ($resource | ConvertTo-Json -Depth 10))
            Invoke-CheckedGo run github.com/tc-hib/go-winres@v0.3.3 make --in $json --arch $architectures --out "cmd/$component/resource" --file-version $version --product-version $version
        } finally { Remove-Item -LiteralPath $json -ErrorAction SilentlyContinue }
    }
    $stage=Join-Path $root ('build/bundle-'+[guid]::NewGuid().ToString('N'))
    $payload=Join-Path $root 'cmd/center/payload'
    New-Item -ItemType Directory -Path $stage | Out-Null
    $services=foreach($arch in '386','amd64'){
        $env:GOARCH=$arch
        $exe=Join-Path $stage "windows-$arch.exe"
        Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w' -o $exe ./cmd/sap-gui-stable
        if ((& $exe version) -cne "sap-gui-stable $version windows/$arch" -or $LASTEXITCODE) { throw "Version check failed $arch" }
        $exe
    }
    if ($SigningThumbprint) { Invoke-ReleaseSigning -Paths $services @signing }
    $env:GOARCH='amd64'
    & (Join-Path $PSScriptRoot 'package.ps1') -Release $stage -Bundle @signing
    $hashes=[ordered]@{}
    foreach($old in Get-ChildItem -LiteralPath $payload -Force){
        if ($old.Name -notin 'README','index.json' -and !(Test-Path -LiteralPath (Join-Path $stage $old.Name))) {throw "Unexpected embedded file $($old.Name)"}
    }
    foreach($item in Get-ChildItem -LiteralPath $stage -File){
        $hashes[$item.Name]=(Get-FileHash -LiteralPath $item.FullName).Hash.ToLowerInvariant()
        Copy-Item -LiteralPath $item.FullName -Destination $payload -Force
    }
    [IO.File]::WriteAllText((Join-Path $payload 'index.json'),([ordered]@{Version=$version;Files=$hashes}|ConvertTo-Json))
    if ($Baseline) { $env:SAP_TEST_BASELINE=(Resolve-Path -LiteralPath $Baseline).Path }
    if(-not $SkipTests){
        foreach($exe in $services){Invoke-CheckedGo run ./cmd/probe $exe}
        foreach($arch in '386','amd64'){
            $env:GOARCH=$arch
            Invoke-CheckedGo vet $overlay ./...
            Invoke-CheckedGo test $overlay -p 1 -count=1 ./...
        }
    }
    $env:GOARCH='386'
    $bootstrap=Join-Path $stage 'SAP-MCP-Setup.exe'
    Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w' -o $bootstrap ./cmd/bootstrap
    # Use the actual distribution filename to catch Windows elevation prompts.
    & $bootstrap --help 2>&1 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Bootstrap launch check failed' }
    $center=Join-Path $stage '管理中心.exe'
    Invoke-CheckedGo build $overlay -trimpath -buildvcs=false -ldflags '-s -w -H=windowsgui' -o $center ./cmd/center
    if ($SigningThumbprint) { Invoke-ReleaseSigning -Paths @($center) @signing }
    if (-not $SkipTests) {
        & python -X utf8 (Join-Path $PSScriptRoot 'check_bundle.py') $center
        if ($LASTEXITCODE) {throw 'Standalone verification failed'}
    }
    New-Item -ItemType Directory -Path $release -Force | Out-Null
    if (Get-ChildItem -LiteralPath $release -Force | Where-Object Name -ne '管理中心.exe'){throw 'Expected a dedicated release folder'}
    Copy-Item -LiteralPath $center -Destination $release -Force
    Get-FileHash -LiteralPath (Join-Path $release '管理中心.exe')
    if ($SigningThumbprint) {
        $validated = Join-Path $root "dist\signed-$buildID"
        [IO.Directory]::Move($destination, $validated)
        Write-Output "Validated signed distribution $validated"
    }
} finally {
    $env:SAP_TEST_BASELINE=$priorBaseline
    $env:GOARCH=$priorArch
    $env:CGO_ENABLED=$priorCgo
    Pop-Location
}
