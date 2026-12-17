param(
    [string]$Dist = (Join-Path $PSScriptRoot '../dist'),
    [Parameter(Mandatory)][ValidatePattern('^[a-fA-F0-9]{40}$')][string]$Thumbprint,
    [switch]$LocalPilot
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'signing.ps1')
$version = & python (Join-Path $PSScriptRoot 'release_version.py')
if ($LASTEXITCODE -or !$version) { throw 'Cannot read release version' }
$folder = (Resolve-Path -LiteralPath (Join-Path $Dist "SAP-GUI-Stable-v$version")).Path
$center=Join-Path $folder '管理中心.exe'
if (!(Test-Path -LiteralPath "$folder.zip")) {
    if (@(Get-ChildItem -LiteralPath $folder -Force).Count -ne 1) {throw 'Unexpected release content'}
    Assert-ReleaseSignature (Get-AuthenticodeSignature -LiteralPath $center) $Thumbprint $false $center
    & python -X utf8 (Join-Path $PSScriptRoot 'check_bundle.py') $center
    if ($LASTEXITCODE) {throw 'Bundle check failed'}
    Get-FileHash -LiteralPath $center
    return
}
$zip = "$folder.zip"
if ($LocalPilot) {
    # Windows cannot establish trust for local trials. Check the PE signatures
    # and the unsigned reference separately before reporting any success.
    & python (Join-Path $PSScriptRoot 'local_pilot.py') --dist $Dist --thumbprint $Thumbprint
    if ($LASTEXITCODE) { throw 'Local trial content or signature validation failed' }
}
$digest = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
if ((Get-Content -Raw -LiteralPath "$zip.sha256").Trim() -cne "$digest  $([IO.Path]::GetFileName($zip))") { throw 'Incorrect archive digest' }
$archive = [IO.Compression.ZipFile]::OpenRead($zip)
try {
    $files = @(Get-ChildItem -LiteralPath $folder -Recurse -File -Force)
    if ($files.Count -ne $archive.Entries.Count) { throw 'Unpacked file count mismatch' }
    foreach ($file in $files) {
        $name = [IO.Path]::GetRelativePath($folder, $file.FullName).Replace([char]92,[char]47)
        $entry = $archive.GetEntry($name)
        if (!$entry) { throw "Missing archive entry $name" }
        $stream = $entry.Open()
        try { $hash = (Get-FileHash -InputStream $stream -Algorithm SHA256).Hash }
        finally { $stream.Dispose() }
        if ($hash -ne (Get-FileHash -LiteralPath $file.FullName).Hash) { throw "Content mismatch $name" }
        if ($file.Extension -ne '.exe') { continue }
        $info = $file.VersionInfo
        if ($info.FileVersion -ne $version -or $info.ProductVersion -ne $version) { throw "Version mismatch $name" }
        $reader = [IO.BinaryReader]::new($file.OpenRead())
        try {
            $reader.BaseStream.Position = 0x3c
            $reader.BaseStream.Position = $reader.ReadUInt32()
            if ($reader.ReadUInt32() -ne 0x4550) { throw "Invalid PE $name" }
            $machine = $reader.ReadUInt16()
        } finally { $reader.Dispose() }
        $expected = if ($name -like 'bin/windows-amd64/*') { 0x8664 } else { 0x14c }
        if ($machine -ne $expected) { throw "Architecture mismatch $name" }
        $sig = Get-AuthenticodeSignature -LiteralPath $file.FullName
        Assert-ReleaseSignature $sig $Thumbprint $false $file.FullName
        Write-Output ('PASS {0} version={1} machine={2:X4} Windows={3}' -f $name,$version,$machine,$sig.Status)
    }
    Write-Output "PASS $($files.Count) files, SHA256 $digest"
} finally { $archive.Dispose() }
