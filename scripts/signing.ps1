function Get-ReleaseCertificate {
    param([Parameter(Mandatory)][string]$Thumbprint)
    if ($Thumbprint -notmatch '\A[0-9a-fA-F]{40}\z') {
        throw 'Expected a 40-character certificate thumbprint'
    }
    $now = Get-Date
    $matchesFound = @(Get-ChildItem -Path Cert:/CurrentUser/My,Cert:/LocalMachine/My -CodeSigningCert -ErrorAction Stop |
        Where-Object {
            $_.Thumbprint -eq $Thumbprint -and $_.HasPrivateKey -and
            $_.NotBefore -le $now -and $now -lt $_.NotAfter
        })
    if ($matchesFound.Count -ne 1) { throw 'Expected one current code signing certificate with a private key' }
    return $matchesFound[0]
}

function Assert-ReleaseSignature {
    param($Signature, [string]$Thumbprint, [bool]$RequireTimestamp)
    if ($null -eq $Signature -or $Signature.Status -ne 'Valid' -or
        $Signature.SignatureType -ne 'Authenticode' -or
        $Signature.SignerCertificate.Thumbprint -ne $Thumbprint -or
        ($RequireTimestamp -and $null -eq $Signature.TimeStamperCertificate)) {
        throw 'Release signature verification failed'
    }
}

function Invoke-ReleaseSigning {
    param([string[]]$Paths, $Certificate, [string]$TimestampServer)
    $options = @{ Certificate=$Certificate; HashAlgorithm='SHA256'; ErrorAction='Stop' }
    if ($TimestampServer) { $options.TimestampServer = $TimestampServer }
    foreach ($path in $Paths) {
        $result = Set-AuthenticodeSignature -LiteralPath $path @options
        if ($result.Status -ne 'Valid') { throw 'Release signing failed' }
    }
    foreach ($path in $Paths) {
        $signature = Get-AuthenticodeSignature -LiteralPath $path -ErrorAction Stop
        Assert-ReleaseSignature $signature $Certificate.Thumbprint ([bool]$TimestampServer)
    }
}

function Update-SignedReleaseNotes {
    param([string]$Release)
    $notices = @{
        '第一次使用请看这里.html' = '当前试用包未签名'
        '使用手册.html' = '本包未签名'
        '使用说明.txt' = '此包未做代码签名'
    }
    foreach ($name in $notices.Keys) {
        $path = Join-Path $Release $name
        $text = [IO.File]::ReadAllText($path)
        if (!$text.Contains($notices[$name])) { throw "Missing signing notice in $name" }
        [IO.File]::WriteAllText($path, $text.Replace($notices[$name], '包内四个程序已签名，请核对发布者'), [Text.UTF8Encoding]::new($false))
    }
}
