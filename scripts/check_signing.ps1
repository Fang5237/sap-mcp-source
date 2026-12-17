# No certificate, external timestamp request or executable is used by this test.
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'signing.ps1')
function Assert-RejectedBuild([scriptblock]$Action, [string]$Expected) {
    try { & $Action } catch {
        if ($_.Exception.Message -notlike $Expected) { throw }
        return
    }
    throw "Expected failure: $Expected"
}

$builder = Join-Path $PSScriptRoot 'build.ps1'
Assert-RejectedBuild { & $builder -SigningThumbprint 'bad' } 'Expected a 40*'
Assert-RejectedBuild { & $builder -SigningThumbprint ('0'*40) -SkipTests } 'Signed builds require tests'
Assert-RejectedBuild { & $builder -TimestampServer 'https://example.invalid' } 'TimestampServer requires*'
Assert-RejectedBuild { & $builder -SigningThumbprint ('0'*40) -TimestampServer 'file:///bad' } 'Expected an HTTP*'

& {
    function Get-ChildItem($Path,[switch]$CodeSigningCert,$ErrorAction) {
        if (!$CodeSigningCert -or $Path.Count -ne 2) { throw 'Unexpected certificate lookup' }
        return $fixtures
    }
    $now = Get-Date
    $valid = [pscustomobject]@{Thumbprint=('A'*40); HasPrivateKey=$true; NotBefore=$now.AddDays(-1); NotAfter=$now.AddDays(1)}
    $fixtures = @($valid)
    if ((Get-ReleaseCertificate ('a'*40)) -ne $valid) { throw 'Failed certificate selection' }
    Assert-RejectedBuild { Get-ReleaseCertificate ('B'*40) } 'Expected one current*'
    $fixtures = @($valid,$valid)
    Assert-RejectedBuild { Get-ReleaseCertificate $valid.Thumbprint } 'Expected one current*'
    $fixtures = @($valid)
    $valid.HasPrivateKey = $false
    Assert-RejectedBuild { Get-ReleaseCertificate $valid.Thumbprint } 'Expected one current*'
    $valid.HasPrivateKey = $true
    $valid.NotAfter = $now.AddMinutes(-1)
    Assert-RejectedBuild { Get-ReleaseCertificate $valid.Thumbprint } 'Expected one current*'
    $valid.NotAfter = $now.AddDays(2)
    $valid.NotBefore = $now.AddDays(1)
    Assert-RejectedBuild { Get-ReleaseCertificate $valid.Thumbprint } 'Expected one current*'
}

$fakeCert = [pscustomobject]@{Thumbprint=('A'*40)}
$server = 'https://example.invalid'
function Set-AuthenticodeSignature($LiteralPath,$Certificate,$HashAlgorithm,$TimestampServer,$ErrorAction) {
    if ($Certificate -ne $fakeCert -or $HashAlgorithm -ne 'SHA256' -or $TimestampServer -ne $server) {
        throw 'Invalid signing parameters'
    }
    $counts.signed++
    if ($case -eq 'sign' -and $counts.signed -eq 4) { return @{Status='UnknownError'} }
    [IO.File]::AppendAllText($LiteralPath, '-simulated')
    return @{Status='Valid'}
}
function Get-AuthenticodeSignature($LiteralPath,$ErrorAction) {
    $counts.verified++
    if ([IO.File]::ReadAllText($LiteralPath) -ne 'fixture-simulated') { throw 'Wrong file' }
    $result = @{Status='Valid'; SignatureType='Authenticode'; SignerCertificate=$fakeCert; TimeStamperCertificate='test'}
    switch ($case) {
        'wrong' { $result.SignerCertificate=@{Thumbprint=('B'*40)} }
        'timestamp' { $result.TimeStamperCertificate=$null }
        'catalog' { $result.SignatureType='Catalog' }
        'archive' { if ($counts.verified -eq 8) { $result.Status='HashMismatch' } }
    }
    return $result
}

$root = Split-Path -Parent $PSScriptRoot
$sandbox = Join-Path ([IO.Path]::GetTempPath()) ('sap-sign-test-'+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $sandbox | Out-Null
Push-Location $root
try {
    $release = Join-Path $sandbox '模拟测试'
    $case='success'
    $counts=@{signed=0;verified=0}
    $staging=Join-Path $sandbox 'bundle'
    New-Item -ItemType Directory -Path $staging | Out-Null
    $artifacts=foreach($name in 'windows-386.exe','windows-amd64.exe','管理中心.exe'){
        $path=Join-Path $staging $name
        [IO.File]::WriteAllText($path,'fixture')
        $path
    }
    Invoke-ReleaseSigning $artifacts[0..1] $fakeCert $server
    & (Join-Path $PSScriptRoot 'package.ps1') -Release $staging -Certificate $fakeCert -Bundle
    Invoke-ReleaseSigning @($artifacts[2]) $fakeCert $server
    if ($counts.signed -ne 3 -or $counts.verified -ne 3 -or !(Get-Content -Raw -LiteralPath (Join-Path $staging '使用手册.html')).Contains('双架构服务已签名')) {throw 'Bundle signing failed'}
    Write-Output 'PASS simulated service pair and standalone center signing'
    $zip = $release+'.zip'
    $package = Join-Path $PSScriptRoot 'package.ps1'
    foreach ($case in 'sign','wrong','timestamp','catalog','archive','success') {
        $counts = @{signed=0; verified=0}
        foreach ($name in '管理中心.exe','安装程序.exe','bin/windows-386/sap-gui-stable.exe','bin/windows-amd64/sap-gui-stable.exe') {
            $path = Join-Path $release $name
            [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($path)) | Out-Null
            [IO.File]::WriteAllText($path,'fixture')
        }
        $run = { & $package -Release $release -Certificate $fakeCert -TimestampServer $server }
        if ($case -ne 'success') {
            $expected = if ($case -eq 'sign') { 'Release signing failed' } else { 'Release signature verification failed' }
            Assert-RejectedBuild $run $expected
            if (@(Get-ChildItem -LiteralPath $sandbox -File).Count) { throw "Published failed build: $case" }
            continue
        }
        & $run | Out-Null
        if ($counts.signed -ne 4 -or $counts.verified -ne 8) { throw 'Incomplete signature coverage' }
        if ((Get-FileHash -LiteralPath $zip).Hash -ne ([IO.File]::ReadAllText($zip+'.sha256') -split '  ')[0]) { throw 'ZIP digest mismatch' }
        $archive = [IO.Compression.ZipFile]::OpenRead($zip)
        try {
            foreach ($name in '第一次使用请看这里.html','使用手册.html','使用说明.txt','SHA256SUMS.txt') {
                $reader = [IO.StreamReader]::new($archive.GetEntry($name).Open())
                try { $content = $reader.ReadToEnd() } finally { $reader.Dispose() }
                if ($name -eq 'SHA256SUMS.txt') {
                    $digest = (Get-FileHash -LiteralPath (Join-Path $release '管理中心.exe')).Hash
                    if ([regex]::Matches($content.ToUpperInvariant(),$digest).Count -ne 4) { throw 'Stale executable hashes' }
                } elseif (!$content.Contains('四个程序已签名')) { throw "Stale signing notice: $name" }
            }
        } finally { $archive.Dispose() }
    }
    Write-Output 'PASS simulated signing, four executable hashes, notices, failure paths and archive recheck'
} finally {
    Pop-Location
    $actual = (Resolve-Path -LiteralPath $sandbox).Path
    if ($actual -ne $sandbox -or (Split-Path -Leaf $actual) -notmatch '^sap-sign-test-[a-f0-9]{32}$') { throw 'Unexpected test directory' }
    Remove-Item -LiteralPath $actual -Recurse -Force
}
