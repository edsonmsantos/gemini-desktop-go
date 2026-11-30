<#
.SYNOPSIS
    Compila o Gemini Desktop para Windows e gera o instalador com Inno Setup.

.DESCRIPTION
    Fluxo:
      1. Le a versao de wails.json (ou usa -Version).
      2. Executa `wails build -platform windows/amd64` (gera build\bin\geminidesktop-go.exe).
      3. Opcionalmente assina o executavel.
      4. Executa o ISCC (Inno Setup 6.3+ ou 7) no .iss versionado.
      5. Mostra caminho, tamanho e SHA-256 do instalador.

    A instalacao e PER-USER (%LOCALAPPDATA%\Programs\Gemini Desktop), sem UAC,
    para preservar o auto-update in-place do aplicativo.

.PARAMETER Version
    Versao semver. Padrao: info.productVersion de wails.json.

.PARAMETER SkipBuild
    Nao recompila o binario; usa o build\bin\geminidesktop-go.exe existente.

.PARAMETER Sign
    Assina o .exe e o instalador. Requer -SignCommand.

.PARAMETER SignCommand
    Template do comando de assinatura com o placeholder $f.
    Ex.: '"C:\Program Files (x86)\Windows Kits\10\bin\x64\signtool.exe" sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 $f'

.PARAMETER SkipExtensionSync
    Nao sincroniza a extensao do navegador a partir de ..\browser-bridge\extension
    antes de compilar. Use quando o repositorio da lib nao estiver ao lado.

.EXAMPLE
    .\scripts\build-windows-installer.ps1

.EXAMPLE
    .\scripts\build-windows-installer.ps1 -SkipBuild

.EXAMPLE
    .\scripts\build-windows-installer.ps1 -Sign -SignCommand '"C:\tools\signtool.exe" sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 $f'
#>
[CmdletBinding()]
param(
    [string]$Version,
    [switch]$SkipBuild,
    [switch]$Sign,
    [string]$SignCommand = '',
    [switch]$SkipExtensionSync
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
$wailsJsonPath = Join-Path $repoRoot 'wails.json'
$issPath = Join-Path $repoRoot 'build\windows\installer\geminidesktop.iss'
$iconPath = Join-Path $repoRoot 'build\windows\icon.ico'
$exePath = Join-Path $repoRoot 'build\bin\geminidesktop-go.exe'
$appName = 'Gemini Desktop'
$extensionSrc = Join-Path (Split-Path -Parent $repoRoot) 'browser-bridge\extension'
$extensionDst = Join-Path $repoRoot 'internal\bridgeext\extension'

function Write-Step([string]$Message) {
    Write-Host ""
    Write-Host "==> $Message" -ForegroundColor Cyan
}

function Write-Ok([string]$Message) {
    Write-Host "    $Message" -ForegroundColor Green
}

function Write-Warn([string]$Message) {
    Write-Host "    $Message" -ForegroundColor Yellow
}

function Fail([string]$Message) {
    throw $Message
}

function Resolve-CommandPath([string]$Name, [string[]]$Fallbacks) {
    $cmd = Get-Command $Name -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    foreach ($candidate in $Fallbacks) {
        if ($candidate -and (Test-Path $candidate)) { return $candidate }
    }
    return $null
}

# Sincroniza a copia embutida da extensao do navegador (internal/bridgeext/extension)
# com o repositorio da lib (..\browser-bridge\extension). //go:embed nao cruza
# modulos, entao o binario precisa da propria copia; este passo evita drift.
function Sync-BrowserExtension {
    if (-not (Test-Path $extensionSrc)) {
        Write-Warn "Origem da extensao nao encontrada: $extensionSrc (mantendo a copia atual)"
        return
    }

    $srcFiles = Get-ChildItem -Path $extensionSrc -File -ErrorAction Stop
    if (-not $srcFiles) {
        Write-Warn "Origem da extensao vazia: $extensionSrc (mantendo a copia atual)"
        return
    }

    if (-not (Test-Path $extensionDst)) {
        New-Item -ItemType Directory -Path $extensionDst -Force | Out-Null
    }

    # Remove arquivos obsoletos da copia antes de recopiar.
    Get-ChildItem -Path $extensionDst -File -ErrorAction SilentlyContinue | Remove-Item -Force

    $changed = 0
    foreach ($file in $srcFiles) {
        $dest = Join-Path $extensionDst $file.Name
        $needsCopy = $true
        if (Test-Path $dest) {
            $destInfo = Get-Item $dest
            if ($destInfo.Length -eq $file.Length -and $destInfo.LastWriteTimeUtc -ge $file.LastWriteTimeUtc) {
                $needsCopy = $false
            }
        }
        if ($needsCopy) {
            Copy-Item $file.FullName $dest -Force
            $changed++
        }
    }

    $total = (Get-ChildItem -Path $extensionDst -File | Measure-Object).Count
    Write-Ok "Extensao sincronizada: $total arquivos ($changed atualizados)"
}

# ---------------------------------------------------------------------------
# Versao
# ---------------------------------------------------------------------------
if (-not (Test-Path $wailsJsonPath)) {
    Fail "wails.json nao encontrado em $wailsJsonPath"
}

$wailsConfig = Get-Content $wailsJsonPath -Raw | ConvertFrom-Json

if (-not $Version) {
    $Version = [string]$wailsConfig.info.productVersion
}
if (-not $Version) {
    Fail 'Versao nao informada e ausente em wails.json. Use -Version x.y.z.'
}
if ($Version -notmatch '^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$') {
    Fail "Versao invalida: '$Version'. Use semver, ex.: 0.5.4 ou 0.5.4-dev.1"
}

if (-not (Test-Path $issPath)) {
    Fail "Script do Inno Setup nao encontrado: $issPath"
}
if (-not (Test-Path $iconPath)) {
    Fail "Icone nao encontrado: $iconPath (rode o build sem -SkipBuild ou restaure build\windows\icon.ico)"
}

Push-Location $repoRoot
try {
    # -----------------------------------------------------------------------
    # Build do binario
    # -----------------------------------------------------------------------
    if (-not $SkipBuild) {
        $wailsExe = Resolve-CommandPath 'wails' @(
            (Join-Path $env:USERPROFILE 'go\bin\wails.exe')
        )
        if (-not $wailsExe) {
            Fail 'Wails CLI nao encontrado. Instale com: go install github.com/wailsapp/wails/v2/cmd/wails@latest'
        }

        $goExe = Resolve-CommandPath 'go' @(
            (Join-Path $env:ProgramFiles 'Go\bin\go.exe'),
            (Join-Path $env:LOCALAPPDATA 'Programs\Go\bin\go.exe')
        )
        if (-not $goExe) {
            Write-Warn 'Go nao encontrado no PATH; o wails build provavelmente vai falhar. Instale Go 1.22+ e reabra o terminal.'
        }

        # O Wails pode pular o npm install por causa do package.json.md5
        # versionado. Em clone limpo, instala as dependencias antes.
        $nodeModules = Join-Path $repoRoot 'frontend\node_modules'
        if (-not (Test-Path $nodeModules)) {
            $npm = Resolve-CommandPath 'npm.cmd' @(
                (Join-Path $env:ProgramFiles 'nodejs\npm.cmd')
            )
            if (-not $npm) {
                Fail 'npm nao encontrado. Instale Node.js 20+ e reabra o terminal.'
            }
            Write-Step 'Instalando dependencias do frontend (npm ci)'
            Push-Location (Join-Path $repoRoot 'frontend')
            try {
                & $npm ci
                if ($LASTEXITCODE -ne 0) {
                    Fail "npm ci falhou (exit $LASTEXITCODE)"
                }
            }
            finally {
                Pop-Location
            }
        }

        # O Wails gera bindings antes de buildar o frontend; o //go:embed
        # all:frontend/dist exige ao menos um arquivo no clone limpo.
        $distDir = Join-Path $repoRoot 'frontend\dist'
        if (-not (Test-Path $distDir)) {
            New-Item -ItemType Directory -Path $distDir -Force | Out-Null
        }
        if (-not (Get-ChildItem -Path $distDir -Force -ErrorAction SilentlyContinue)) {
            New-Item -ItemType File -Path (Join-Path $distDir '.gitkeep') -Force | Out-Null
        }

        Write-Step "Compilando binario Windows amd64 (v$Version)"
        # Sincroniza a extensao embutida ANTES de compilar (embed e estatico).
        if (-not $SkipExtensionSync) {
            Sync-BrowserExtension
        }
        # O wails escreve logs do app em stderr; com $ErrorActionPreference='Stop'
        # isso seria tratado como erro nativo. Redireciona tudo e avalia pelo
        # exit code real + existencia do artefato.
        $prevEAP = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try {
            & $wailsExe build -platform windows/amd64 -clean `
                -ldflags "-X geminidesktop-go/internal/updater.AppVersion=$Version" *>&1 |
                ForEach-Object { Write-Host $_ }
            $wailsExit = $LASTEXITCODE
        }
        finally {
            $ErrorActionPreference = $prevEAP
        }
        if ($wailsExit -ne 0 -or -not (Test-Path $exePath)) {
            Fail "wails build falhou (exit $wailsExit)"
        }
    }
    else {
        Write-Warn 'Build do binario pulado (-SkipBuild).'
    }

    if (-not (Test-Path $exePath)) {
        Fail "Binario nao encontrado: $exePath. Rode sem -SkipBuild."
    }
    Write-Ok "Binario: $exePath"

    # -----------------------------------------------------------------------
    # Assinatura do executavel (opcional)
    # -----------------------------------------------------------------------
    if ($Sign) {
        if (-not $SignCommand) {
            Fail 'Use -SignCommand com um template contendo $f. Ex.: signtool.exe sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 $f'
        }
        if ($SignCommand.IndexOf('$f') -lt 0) {
            Fail 'O -SignCommand precisa conter o placeholder $f (arquivo a assinar).'
        }

        Write-Step 'Assinando o executavel'
        $exeSignLine = $SignCommand.Replace('$f', '"' + $exePath + '"')
        Invoke-Expression $exeSignLine
        if ($LASTEXITCODE -ne 0) {
            Fail "Falha ao assinar o executavel (exit $LASTEXITCODE)"
        }
        Write-Ok 'Executavel assinado.'
    }

    # -----------------------------------------------------------------------
    # Inno Setup
    # -----------------------------------------------------------------------
    $isccCandidates = @()
    if ($env:ProgramFiles) {
        $isccCandidates += (Join-Path $env:ProgramFiles 'Inno Setup 7\ISCC.exe')
        $isccCandidates += (Join-Path $env:ProgramFiles 'Inno Setup 6\ISCC.exe')
    }
    if (${env:ProgramFiles(x86)}) {
        $isccCandidates += (Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 7\ISCC.exe')
        $isccCandidates += (Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 6\ISCC.exe')
    }
    if ($env:LOCALAPPDATA) {
        $isccCandidates += (Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 7\ISCC.exe')
        $isccCandidates += (Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe')
        $isccCandidates += (Join-Path $env:LOCALAPPDATA 'Inno Setup 6\ISCC.exe')
    }
    $iscc = Resolve-CommandPath 'iscc' $isccCandidates
    if (-not $iscc) {
        Fail 'ISCC.exe (Inno Setup 6.3+ ou 7) nao encontrado. Instale com: winget install -e --id JRSoftware.InnoSetup'
    }

    $numericVersion = ($Version -split '-')[0]
    if ($numericVersion -notmatch '^\d+\.\d+\.\d+$') {
        $numericVersion = '0.0.0.0'
    }
    else {
        $numericVersion = "$numericVersion.0"
    }

    $isccArgs = @('/Qp', "/DMyAppVersion=$Version", "/DMyAppVersionNumeric=$numericVersion")

    if ($Sign) {
        $isccArgs += "/Ssigntool=$SignCommand"
        $isccArgs += '/DSignedBuild=1'
    }
    $isccArgs += $issPath

    Write-Step "Gerando instalador (v$Version) com $iscc"
    & $iscc @isccArgs
    if ($LASTEXITCODE -ne 0) {
        Fail "ISCC falhou (exit $LASTEXITCODE)"
    }

    $setupPath = Join-Path $repoRoot ("build\bin\GeminiDesktop-Setup-$Version.exe")
    if (-not (Test-Path $setupPath)) {
        Fail "Instalador nao encontrado apos o build: $setupPath"
    }

    $setupItem = Get-Item $setupPath
    $hash = (Get-FileHash $setupPath -Algorithm SHA256).Hash.ToLowerInvariant()
    $sizeMb = [math]::Round($setupItem.Length / 1MB, 1)

    Write-Step 'Instalador gerado'
    Write-Ok $setupPath
    Write-Ok ("{0} MB | SHA-256: {1}" -f $sizeMb, $hash)
    Write-Ok ("App: $appName $Version (per-user, sem UAC)")
}
finally {
    Pop-Location
}
