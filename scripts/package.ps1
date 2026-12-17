param([Parameter(Mandatory)][string]$Release, $Certificate, [string]$TimestampServer,[switch]$Bundle)
$ErrorActionPreference='Stop'
$root=Split-Path -Parent $PSScriptRoot
$utf8=[Text.UTF8Encoding]::new($false)
$files=@('管理中心.exe','安装程序.exe','bin/windows-386/sap-gui-stable.exe','bin/windows-amd64/sap-gui-stable.exe')
if ($Certificate -and !$Bundle) {
    . (Join-Path $PSScriptRoot 'signing.ps1')
    $paths = foreach ($name in $files) { Join-Path $Release $name }
    Invoke-ReleaseSigning $paths $Certificate $TimestampServer
}
$docNames=[string[]](Get-ChildItem (Join-Path $root 'docs') -File | Where-Object { $_.Extension -in '.txt','.html','.png' } | Select-Object -ExpandProperty Name)
[Array]::Sort($docNames,[StringComparer]::Ordinal)
foreach($docName in $docNames){
    $doc=Get-Item -LiteralPath (Join-Path $root "docs/$docName")
    if ($Bundle -and [IO.Path]::GetExtension($docName) -eq '.png') {continue}
    Copy-Item -LiteralPath $doc.FullName -Destination $Release -Force
    $files+=$doc.Name
}
if ($Certificate) { Update-SignedReleaseNotes $Release -Bundle:$Bundle }
$modules=go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}' ./cmd/bootstrap ./cmd/setup ./cmd/sap-gui-stable ./cmd/center
if($LASTEXITCODE){throw 'Cannot enumerate Go dependencies'}
$modules+=('Go runtime|'+(go env GOROOT))
$orderedModules = [Collections.Generic.SortedSet[string]]::new([StringComparer]::OrdinalIgnoreCase)
foreach ($moduleLine in $modules) { [void]$orderedModules.Add($moduleLine) }
$licenses=foreach($line in $orderedModules){
    if(!$line){continue}
    $label,$dir=$line.Split('|',2)
    $notices=Get-ChildItem -LiteralPath $dir -File | Where-Object {$_.Name -match '^(LICEN[CS]E|NOTICE)(\..*)?$'}
    if(!$notices){throw "No license for $label"}
    $noticePaths = [string[]]@($notices | Select-Object -ExpandProperty FullName)
    [Array]::Sort($noticePaths,[StringComparer]::Ordinal)
    foreach($noticePath in $noticePaths){$label; [IO.File]::ReadAllText($noticePath); ''}
}
[IO.File]::WriteAllLines((Join-Path $Release 'THIRD-PARTY.txt'),[string[]]$licenses,$utf8)
if ($Bundle) {return}
$files+='THIRD-PARTY.txt'
$lines=foreach($name in $files){
    (Get-FileHash -LiteralPath (Join-Path $Release $name) -Algorithm SHA256).Hash.ToLowerInvariant()+'  '+$name
}
[IO.File]::WriteAllLines((Join-Path $Release 'SHA256SUMS.txt'),[string[]]$lines,$utf8)
$files+='SHA256SUMS.txt'
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip=$Release+'.zip'
$temp=$zip+'.'+[guid]::NewGuid().ToString('N')
try {
    $archive=[IO.Compression.ZipFile]::Open($temp,[IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach($name in $files){
            $entry=$archive.CreateEntry($name)
            # ZIP metadata must not depend on local build time or checkout timestamps.
            $entry.LastWriteTime=[DateTimeOffset]::new(1980,1,1,0,0,0,[TimeSpan]::Zero)
            $inputFile=[IO.File]::OpenRead((Join-Path $Release $name))
            try {
                $outputFile=$entry.Open()
                try { $inputFile.CopyTo($outputFile) } finally { $outputFile.Dispose() }
            } finally { $inputFile.Dispose() }
        }
    } finally {$archive.Dispose()}
    if ($Certificate) {
        $archive = [IO.Compression.ZipFile]::OpenRead($temp)
        try {
            foreach ($line in $lines) {
                $digest,$member = $line -split '  ',2
                if (!$member.EndsWith('.exe')) { continue }
                $path = $temp + '.exe'
                try {
                    [IO.Compression.ZipFileExtensions]::ExtractToFile($archive.GetEntry($member),$path)
                    if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $digest) {
                        throw "Archived executable changed: $member"
                    }
                    $signature = Get-AuthenticodeSignature -LiteralPath $path -ErrorAction Stop
                    Assert-ReleaseSignature $signature $Certificate.Thumbprint ([bool]$TimestampServer) $path
                } finally {
                    if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }
                }
            }
        } finally { $archive.Dispose() }
    }
    Move-Item -LiteralPath $temp -Destination $zip -Force
} finally {
    if (Test-Path -LiteralPath $temp) { Remove-Item -LiteralPath $temp }
}
$hash=(Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
[IO.File]::WriteAllText($zip+'.sha256',$hash+'  '+[IO.Path]::GetFileName($zip),$utf8)
Write-Output "ZIP SHA256 $hash"
