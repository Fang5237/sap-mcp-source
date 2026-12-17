[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^\d+\.\d+\.\d+$')][string]$Version,
    [switch]$DryRun,
    [string]$PreviousV210
)
$ErrorActionPreference = 'Stop'
$options = @()
if ($DryRun) { $options += '--dry-run' }
if ($PreviousV210) {
    $options += @('--previous-v210', (Resolve-Path -LiteralPath $PreviousV210 -ErrorAction Stop).Path)
}
& python -X utf8 (Join-Path $PSScriptRoot 'publish.py') $Version @options
if ($LASTEXITCODE -ne 0) { throw "Release failed ($LASTEXITCODE)" }
