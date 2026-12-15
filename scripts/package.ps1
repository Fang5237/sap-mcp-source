param([Parameter(Mandatory)][string]$Release)
$ErrorActionPreference='Stop'
$root=Split-Path -Parent $PSScriptRoot
$utf8=[Text.UTF8Encoding]::new($false)
$files=@('管理中心.exe','安装程序.exe','bin/windows-386/sap-gui-stable.exe','bin/windows-amd64/sap-gui-stable.exe')
foreach($doc in Get-ChildItem (Join-Path $root 'docs') -File | Where-Object { $_.Extension -in '.txt','.html','.png' }){
    Copy-Item -LiteralPath $doc.FullName -Destination $Release -Force
    $files+=$doc.Name
}
$modules=go list -deps -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}' ./cmd/setup ./cmd/sap-gui-stable ./cmd/center
if($LASTEXITCODE){throw 'Cannot enumerate Go dependencies'}
$modules+=('Go runtime|'+(go env GOROOT))
$licenses=foreach($line in ($modules | Sort-Object -Unique)){
    if(!$line){continue}
    $label,$dir=$line.Split('|',2)
    $notices=Get-ChildItem -LiteralPath $dir -File | Where-Object {$_.Name -match '^(LICEN[CS]E|NOTICE)(\..*)?$'}
    if(!$notices){throw "No license for $label"}
    foreach($item in $notices){$label; [IO.File]::ReadAllText($item.FullName); ''}
}
[IO.File]::WriteAllLines((Join-Path $Release 'THIRD-PARTY.txt'),[string[]]$licenses,$utf8)
$files+='THIRD-PARTY.txt'
$lines=foreach($name in $files){
    (Get-FileHash -LiteralPath (Join-Path $Release $name) -Algorithm SHA256).Hash.ToLowerInvariant()+'  '+$name
}
[IO.File]::WriteAllLines((Join-Path $Release 'SHA256SUMS.txt'),[string[]]$lines,$utf8)
$files+='SHA256SUMS.txt'
Add-Type -AssemblyName System.IO.Compression.FileSystem
$zip=$Release+'.zip'
$temp=$zip+'.'+[guid]::NewGuid().ToString('N')
$archive=[IO.Compression.ZipFile]::Open($temp,[IO.Compression.ZipArchiveMode]::Create)
try {
    foreach($name in $files){
        [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive,(Join-Path $Release $name),$name) | Out-Null
    }
} finally {$archive.Dispose()}
Move-Item -LiteralPath $temp -Destination $zip -Force
$hash=(Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
[IO.File]::WriteAllText($zip+'.sha256',$hash+'  '+[IO.Path]::GetFileName($zip),$utf8)
Write-Output "ZIP SHA256 $hash"
