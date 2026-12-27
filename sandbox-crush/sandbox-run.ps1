#Requires -Version 7.4
$ErrorActionPreference = 'Stop'

# Launch Crush in the isolated Podman sandbox. API keys are read from Windows
# Credential Manager (targets `crush/<NAME>`) and passed straight to podman as
# `-e NAME=value` flags. They never go through a temp file or the environment.
$sbx  = $PSScriptRoot
$here = Split-Path -Parent $sbx
if (-not (Test-Path -LiteralPath (Join-Path $sbx 'crush.json'))) {
    throw "crush.json not found under $sbx"
}

if (-not (Get-Module -ListAvailable -Name TUN.CredentialManager)) {
    throw 'TUN.CredentialManager module is not installed. Run sandbox-crush/migrate-crush-keys.ps1 first.'
}
Import-Module TUN.CredentialManager

$keys = 'DEEPSEEK_API_KEY', 'KIMI_API_KEY', 'MISTRAL_API_KEY', 'MOONSHOT_API_KEY', 'GEMINI_API_KEY'
$envFlags = @()
foreach ($k in $keys) {
    $cred = Get-StoredCredential -Target "crush/$k" -ErrorAction SilentlyContinue
    if ($cred) {
        $pw = $cred.GetNetworkCredential().Password
        $envFlags += @('-e', "$k=$pw")
    }
}
if ($envFlags.Count -eq 0) {
    throw 'No crush/* API keys found in Windows Credential Manager.'
}

$envFlags += @('-e', 'LANG=C.UTF-8')
$envFlags += @('-e', 'LC_CTYPE=C.UTF-8')
$envFlags += @('-e', 'TERM=xterm-256color')
$envFlags += @('-e', 'COLORTERM=truecolor')

$outDir = Join-Path $sbx '.sandbox-out'
New-Item -ItemType Directory -Force -Path $outDir | Out-Null

$runArgs = @('run', '-it', '--rm') + $envFlags + @(
    '-v', "${here}:/src:ro",
    '-v', "${outDir}:/out",
    '-v', "${sbx}/crush.json:/root/.config/crush/crush.json:ro",
    '-v', "$HOME/.local/share/open-pstack/pstack/skills:/root/.config/crush/skills:ro",
    '-v', 'crush-go-mod:/go/pkg/mod',
    
    '-v', 'crush-go-build:/root/.cache/go-build',
    'crush-go-sandbox', '--yolo'
)

& podman @runArgs
exit $LASTEXITCODE
