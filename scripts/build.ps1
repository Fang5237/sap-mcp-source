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
    foreach ($component in 'center','setup','sap-gui-stable') {
        $architectures = if ($component -in 'sap-gui-stable','center') { '386,amd64' } else { '386' }
        $info = @{ProductName='SAP GUI Stable';InternalName=$component;FileDescription="SAP GUI Stable $component"}
        $resource = @{RT_VERSION=@{'#1'=@{'0000'=@{info=@{'0409'=$info}}}}}
        if ($component -in 'center','setup') {
            $resource.RT_MANIFEST=@{'#1'=@{'0409'='app.manifest'}}
        }
        $json=Join-Path $root "cmd/$component/version-$([guid]::NewGuid()).json"
        try {
            [IO.File]::WriteAllText($json, ($resource | ConvertTo-Json -Depth 10))
            Invoke-CheckedGo run github.com/tc-hib/go-winres@v0.3.3 make --in $json --arch $architectures --out "cmd/$component/resource" --file-version $version --product-version $version
        } finally { Remove-Item -LiteralPath $json -ErrorAction SilentlyContinue }
    }
    foreach($arch in @('386','amd64')){
        $env:GOARCH=$arch
        $directory=Join-Path $release "bin\windows-$arch"
        New-Item -ItemType Directory -Path $directory -Force | Out-Null
        if(-not $SkipTests){
            Invoke-CheckedGo vet $overlay ./...
            Invoke-CheckedGo test $overlay -p 1 -count=1 ./...
        }
        $exe=Join-Path $directory 'sap-gui-stable.exe'
        Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w' -o $exe ./cmd/sap-gui-stable
        & $exe version
        if($LASTEXITCODE -ne 0){throw "Version check failed $arch"}
    }
    $env:GOARCH='386'
    Invoke-CheckedGo build $overlay -trimpath -buildvcs=false -ldflags '-s -w -H=windowsgui' -o (Join-Path $release '管理中心.exe') ./cmd/center
    Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w' -o (Join-Path $release '安装程序.exe') ./cmd/setup
    $env:GOARCH='amd64'
    if(-not $SkipTests){
        foreach($arch in @('386','amd64')){
            Invoke-CheckedGo run ./cmd/probe (Join-Path $release "bin\windows-$arch\sap-gui-stable.exe")
        }
    }
    & (Join-Path $PSScriptRoot 'package.ps1') -Release $release @signing
    if(-not $SkipTests){
        $upgradeArgs = @()
        if ($Baseline) { $upgradeArgs = @('--baseline', $Baseline) }
        & python (Join-Path $PSScriptRoot 'check_install.py') --dist (Split-Path -Parent $release) @upgradeArgs
        if($LASTEXITCODE){throw 'Isolated package verification failed'}
    }
    if ($SigningThumbprint) {
        $validated = Join-Path $root "dist\signed-$buildID"
        [IO.Directory]::Move($destination, $validated)
        Write-Output "Validated signed distribution $validated"
    }
} finally {
    $env:GOARCH=$priorArch
    $env:CGO_ENABLED=$priorCgo
    Pop-Location
}
