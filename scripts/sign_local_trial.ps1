# Local self-signed pilot only. Never called by the enterprise build.
param([Parameter(Mandatory)][string]$Folder, [Parameter(Mandatory)][string]$Thumbprint)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'signing.ps1')
$cert = Get-ReleaseCertificate $Thumbprint
if ($cert.Subject -ne 'CN=SAP GUI Stable - Local Pilot' -or $cert.Issuer -ne $cert.Subject) {
    throw 'Expected the local self-signed pilot certificate'
}
$dir = Get-Item -LiteralPath $Folder
$dist = Join-Path (Split-Path $PSScriptRoot -Parent) 'dist'
if ($dir.Parent.Parent.FullName -ne $dist -or $dir.Parent.Name -notlike 'pending-pilot-*') {
    throw 'Expected an isolated pilot staging directory'
}
foreach ($name in '管理中心.exe','安装程序.exe','bin/windows-386/sap-gui-stable.exe','bin/windows-amd64/sap-gui-stable.exe') {
    $file = Join-Path $Folder $name
    if ((Get-AuthenticodeSignature -LiteralPath $file).Status -ne 'NotSigned') {
        throw 'Expected an unsigned executable'
    }
    $result = Set-AuthenticodeSignature -LiteralPath $file -Certificate $cert -HashAlgorithm SHA256
    if ($result.SignerCertificate.Thumbprint -ne $Thumbprint -or $result.SignatureType -ne 'Authenticode') {
        throw 'Unexpected local pilot signer or signature type'
    }
    Write-Output "Local trial $name Windows status $($result.Status)"
}
