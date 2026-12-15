[CmdletBinding()]
param(
    [switch]$SkipTests,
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
    foreach($arch in @('386','amd64')){
        $env:GOARCH=$arch
        $directory=Join-Path $release "bin\windows-$arch"
        New-Item -ItemType Directory -Path $directory -Force | Out-Null
        if(-not $SkipTests){
            Invoke-CheckedGo vet ./...
            Invoke-CheckedGo test -count=1 ./...
        }
        $exe=Join-Path $directory 'sap-gui-stable.exe'
        Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w' -o $exe ./cmd/sap-gui-stable
        & $exe version
        if($LASTEXITCODE -ne 0){throw "Version check failed $arch"}
    }
    Invoke-CheckedGo run github.com/akavel/rsrc@v0.10.2 -arch 386 -manifest cmd/center/app.manifest -o cmd/center/resource_windows_386.syso
    $env:GOARCH='386'
    Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w -H=windowsgui' -o (Join-Path $release '管理中心.exe') ./cmd/center
    Invoke-CheckedGo build -trimpath -buildvcs=false -ldflags '-s -w' -o (Join-Path $release '安装程序.exe') ./cmd/setup
    $env:GOARCH='amd64'
    if(-not $SkipTests){
        foreach($arch in @('386','amd64')){
            Invoke-CheckedGo run ./cmd/probe (Join-Path $release "bin\windows-$arch\sap-gui-stable.exe")
        }
    }
    & (Join-Path $PSScriptRoot 'package.ps1') -Release $release @signing
    if(-not $SkipTests){
        & python (Join-Path $PSScriptRoot 'check_install.py') --dist (Split-Path -Parent $release)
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
