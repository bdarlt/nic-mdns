#Requires -Version 7.4
$ErrorActionPreference = 'Stop'

# 1. Ensure CredentialManager module is installed
if (-not (Get-Module -ListAvailable -Name TUN.CredentialManager)) {
    Write-Host 'Installing CredentialManager module for CurrentUser...' -ForegroundColor Cyan
    Install-Module TUN.CredentialManager -Scope CurrentUser -Force
}
Import-Module TUN.CredentialManager

# 2. Locate source crush.json on Windows
$src = @(
    "$env:LOCALAPPDATA\crush\crush.json",
    "$HOME\.config\crush\crush.json"
) | Where-Object { Test-Path $_ } | Select-Object -First 1

if (-not $src) {
    throw 'Could not find crush.json in %LOCALAPPDATA%\crush or ~/.config/crush'
}

$outDir = "$HOME\.config\crush"
New-Item -ItemType Directory -Force -Path $outDir | Out-Null
$outFile = "$outDir\crush.json"

# 3. Backup original before modifying
$backupFile = "$src.bak-$(Get-Date -Format 'yyyyMMdd-HHmmss')"
Copy-Item -Path $src -Destination $backupFile -Force
$backupFileCreated = Test-Path -Path $backupFile -PathType Leaf
if ( -not $backupFileCreated) {
    throw "Backup File ($backupFile) wasn't created: Aborting"
}
Write-Host "Backed up original config to: $backupFile" -ForegroundColor DarkGray

# 4. Parse JSON, store raw keys in Windows Credential Manager, and replace with $ENV_VAR
$cfg = Get-Content -Path $src -Raw -Encoding utf8 | ConvertFrom-Json
$migrated = [System.Collections.Generic.List[string]]::new()

if ($cfg.providers) {
    foreach ($prop in $cfg.providers.PSObject.Properties) {
        $providerName = $prop.Name
        $providerObj  = $prop.Value

        if ($providerObj.api_key -and -not $providerObj.api_key.StartsWith('$')) {
            $varName = ($providerName -replace '[^a-zA-Z0-9]', '_').ToUpper() + '_API_KEY'
            $target  = "crush/$varName"

            New-StoredCredential `
                -Target $target `
                -UserName 'crush' `
                -Password $providerObj.api_key `
                -Persist LocalMachine | Out-Null

            $providerObj.api_key = "`$$varName"
            $migrated.Add($varName)
            Write-Host "Stored $target in Windows Credential Manager" -ForegroundColor Green
        }
    }
}

# 5. Write sanitized crush.json (native utf8NoBOM in pwsh 7)
$cfg | ConvertTo-Json -Depth 10 | Set-Content -Path $outFile -Encoding utf8NoBOM

Write-Host "`nSanitized config written to: $outFile" -ForegroundColor Cyan
if ($migrated.Count -gt 0) {
    $formattedKeys = ($migrated | ForEach-Object { "'$_'" }) -join ', '
    Write-Host 'Add these variable names to your Taskfile $keys array:' -ForegroundColor Yellow
    Write-Host "  `$keys = @($formattedKeys)"
} else {
    Write-Host 'No raw API keys found (already sanitized or empty).' -ForegroundColor Yellow
}
