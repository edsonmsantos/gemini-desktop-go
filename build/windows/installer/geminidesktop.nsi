; ============================================================================
; Gemini Desktop - Instalador Windows (NSIS 3.x - compila nativamente no Linux)
; ============================================================================
;
; Instalacao PER-USER (sem UAC), em %LOCALAPPDATA%\Programs\Gemini Desktop.
; Isso e proposital: o auto-update do app (internal/updater) substitui o .exe
; no proprio diretorio de instalacao. Instalar em Program Files exigiria
; elevacao a cada atualizacao e quebraria o fluxo silencioso atual.
;
; Gerar o instalador no Linux:
;   ./scripts/build-windows-installer.sh
;   ./scripts/build-windows-installer.sh --version 0.5.5 --skip-build
;
; Ou diretamente:
;   makensis -DAPP_VERSION=0.5.5 -DAPP_VERSION_NUMERIC=0.5.5.0 build/windows/installer/geminidesktop.nsi
;
; Requisitos no Ubuntu/Debian:
;   sudo apt install -y nsis
; ============================================================================

Unicode True

!ifndef APP_VERSION
  !define APP_VERSION "0.5.5"
!endif

!ifndef APP_VERSION_NUMERIC
  !define APP_VERSION_NUMERIC "0.0.0.0"
!endif

!define APP_NAME "Gemini Desktop"
!define APP_EXE_NAME "geminidesktop-go.exe"
!define APP_PUBLISHER "GeminiDesktop"
!define APP_URL "https://gemini.stivetec.com"
!define APP_DIR_NAME "Gemini Desktop"
!define UNINSTALL_REG_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\GeminiDesktop"
!define APP_PATHS_REG_KEY "Software\Microsoft\Windows\CurrentVersion\App Paths\${APP_EXE_NAME}"
!define WEBVIEW2_CLIENT_KEY "SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"
!define WEBVIEW2_BOOTSTRAPPER_URL "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
!define WEBVIEW2_DOWNLOAD_PAGE "https://developer.microsoft.com/microsoft-edge/webview2/"

; ----------------------------------------------------------------------------
; Configuracoes gerais e compressao
; ----------------------------------------------------------------------------
Name "${APP_NAME} ${APP_VERSION}"
OutFile "..\..\bin\GeminiDesktop-Setup-${APP_VERSION}.exe"
InstallDir "$LOCALAPPDATA\Programs\${APP_DIR_NAME}"
InstallDirRegKey HKCU "${UNINSTALL_REG_KEY}" "InstallLocation"
RequestExecutionLevel user

SetCompressor /SOLID lzma
SetCompressorDictSize 32

VIProductVersion "${APP_VERSION_NUMERIC}"
VIAddVersionKey "ProductName" "${APP_NAME}"
VIAddVersionKey "CompanyName" "${APP_PUBLISHER}"
VIAddVersionKey "LegalCopyright" "Copyright 2026"
VIAddVersionKey "FileDescription" "${APP_NAME} Setup"
VIAddVersionKey "FileVersion" "${APP_VERSION}"
VIAddVersionKey "ProductVersion" "${APP_VERSION}"

; ----------------------------------------------------------------------------
; Includes padrao NSIS
; ----------------------------------------------------------------------------
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "WinVer.nsh"
!include "x64.nsh"
!include "FileFunc.nsh"

; ----------------------------------------------------------------------------
; Interface Moderna (MUI2)
; ----------------------------------------------------------------------------
!define MUI_ABORTWARNING
!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"

; Lembra o idioma escolhido para o desinstalador
!define MUI_LANGDLL_REGISTRY_ROOT "HKCU"
!define MUI_LANGDLL_REGISTRY_KEY "${UNINSTALL_REG_KEY}"
!define MUI_LANGDLL_REGISTRY_VALUENAME "InstallerLanguage"

; Paginas de instalacao
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_LICENSE "..\..\..\LICENSE"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES

!define MUI_FINISHPAGE_RUN "$INSTDIR\${APP_EXE_NAME}"
!insertmacro MUI_PAGE_FINISH

; Paginas de desinstalacao
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

; Idiomas suportados
!insertmacro MUI_LANGUAGE "PortugueseBR"
!insertmacro MUI_LANGUAGE "English"

; ----------------------------------------------------------------------------
; Strings localizadas
; ----------------------------------------------------------------------------
LangString SEC_APP_NAME ${LANG_PORTUGUESEBR} "${APP_NAME}"
LangString SEC_APP_NAME ${LANG_ENGLISH} "${APP_NAME}"

LangString SEC_APP_DESC ${LANG_PORTUGUESEBR} "Instala o ${APP_NAME} e o atalho no Menu Iniciar."
LangString SEC_APP_DESC ${LANG_ENGLISH} "Installs ${APP_NAME} and the Start Menu shortcut."

LangString SEC_DESKTOP_NAME ${LANG_PORTUGUESEBR} "Criar atalho na Area de Trabalho"
LangString SEC_DESKTOP_NAME ${LANG_ENGLISH} "Create Desktop shortcut"

LangString SEC_DESKTOP_DESC ${LANG_PORTUGUESEBR} "Adiciona um icone do ${APP_NAME} na Area de Trabalho."
LangString SEC_DESKTOP_DESC ${LANG_ENGLISH} "Adds a ${APP_NAME} icon on the Desktop."

LangString ERR_WIN64 ${LANG_PORTUGUESEBR} "O ${APP_NAME} requer Windows 64 bits (x64)."
LangString ERR_WIN64 ${LANG_ENGLISH} "${APP_NAME} requires 64-bit Windows (x64)."

LangString ERR_WIN10 ${LANG_PORTUGUESEBR} "O ${APP_NAME} requer Windows 10 (1809) ou superior."
LangString ERR_WIN10 ${LANG_ENGLISH} "${APP_NAME} requires Windows 10 (1809) or newer."

LangString MSG_WV2_ASK ${LANG_PORTUGUESEBR} "O ${APP_NAME} usa o Microsoft Edge WebView2 para renderizar a interface.$\r$\n$\r$\nO WebView2 nao foi encontrado neste computador. Deseja baixar e instalar agora?$\r$\n(download de ~2 MB; o runtime ocupa ~100 MB e pode solicitar confirmacao do Windows)"
LangString MSG_WV2_ASK ${LANG_ENGLISH} "${APP_NAME} uses the Microsoft Edge WebView2 runtime to render its interface.$\r$\n$\r$\nWebView2 was not found on this computer. Do you want to download and install it now?$\r$\n(~2 MB download; the runtime uses ~100 MB and may ask for Windows confirmation)"

LangString MSG_WV2_DECLINED ${LANG_PORTUGUESEBR} "Sem o WebView2 o aplicativo nao inicia.$\r$\nInstale manualmente e execute este instalador novamente: ${WEBVIEW2_DOWNLOAD_PAGE}"
LangString MSG_WV2_DECLINED ${LANG_ENGLISH} "The application cannot start without WebView2.$\r$\nInstall it manually and run this installer again: ${WEBVIEW2_DOWNLOAD_PAGE}"

LangString MSG_WV2_DL_FAIL ${LANG_PORTUGUESEBR} "Nao foi possivel baixar o instalador do WebView2.$\r$\nVerifique sua conexao e tente novamente, ou instale manualmente: ${WEBVIEW2_DOWNLOAD_PAGE}"
LangString MSG_WV2_DL_FAIL ${LANG_ENGLISH} "Could not download the WebView2 installer.$\r$\nCheck your connection and try again, or install it manually: ${WEBVIEW2_DOWNLOAD_PAGE}"

LangString MSG_WV2_EXEC_FAIL ${LANG_PORTUGUESEBR} "Falha ao executar o instalador do WebView2 (codigo $R0).$\r$\nSe a instalacao foi cancelada no UAC, tente novamente."
LangString MSG_WV2_EXEC_FAIL ${LANG_ENGLISH} "Failed to run the WebView2 installer (exit code $R0).$\r$\nIf installation was cancelled at UAC, please try again."

LangString MSG_WV2_STILL_MISSING ${LANG_PORTUGUESEBR} "O WebView2 continua indisponivel. Instale manualmente e execute este instalador novamente: ${WEBVIEW2_DOWNLOAD_PAGE}"
LangString MSG_WV2_STILL_MISSING ${LANG_ENGLISH} "WebView2 is still unavailable. Install it manually and run this installer again: ${WEBVIEW2_DOWNLOAD_PAGE}"

LangString MSG_APP_RUNNING ${LANG_PORTUGUESEBR} "O ${APP_NAME} esta em execucao.$\r$\n$\r$\nFeche o aplicativo (inclusive pelo icone na bandeja do sistema) e clique em Repetir.$\r$\nSeus dados e conversas nao serao afetados."
LangString MSG_APP_RUNNING ${LANG_ENGLISH} "${APP_NAME} is running.$\r$\n$\r$\nClose the application (including the tray icon) and click Retry.$\r$\nYour data and conversations will not be affected."

LangString MSG_APP_RUNNING_ABORT ${LANG_PORTUGUESEBR} "Operacao cancelada: feche o ${APP_NAME} e execute novamente."
LangString MSG_APP_RUNNING_ABORT ${LANG_ENGLISH} "Operation cancelled: close ${APP_NAME} and run again."

LangString MSG_UNINST_DATA ${LANG_PORTUGUESEBR} "Deseja remover tambem seus dados do ${APP_NAME}?$\r$\n$\r$\nIsso apaga conversas, configuracoes, anexos e logs em:$\r$\n  %USERPROFILE%\.geminidesktop$\r$\n  %APPDATA%\geminidesktop$\r$\n$\r$\nEscolha $\"Nao$\" para manter tudo para uma futura reinstalacao."
LangString MSG_UNINST_DATA ${LANG_ENGLISH} "Do you also want to remove your ${APP_NAME} data?$\r$\n$\r$\nThis deletes conversations, settings, attachments and logs in:$\r$\n  %USERPROFILE%\.geminidesktop$\r$\n  %APPDATA%\geminidesktop$\r$\n$\r$\nChoose $\"No$\" to keep everything for a future reinstall."

; ----------------------------------------------------------------------------
; Funcoes auxiliares de instalacao
; ----------------------------------------------------------------------------

; Retorna "1" em $R9 se o WebView2 Runtime estiver instalado, senao "".
Function CheckWebView2
  StrCpy $R9 ""

  ReadRegStr $R8 HKCU "${WEBVIEW2_CLIENT_KEY}" "pv"
  ${If} $R8 != ""
  ${AndIf} $R8 != "0.0.0.0"
    StrCpy $R9 "1"
    Return
  ${EndIf}

  SetRegView 32
  ReadRegStr $R8 HKLM "${WEBVIEW2_CLIENT_KEY}" "pv"
  ${If} $R8 != ""
  ${AndIf} $R8 != "0.0.0.0"
    StrCpy $R9 "1"
    Return
  ${EndIf}

  SetRegView 64
  ReadRegStr $R8 HKLM "${WEBVIEW2_CLIENT_KEY}" "pv"
  SetRegView 32
  ${If} $R8 != ""
  ${AndIf} $R8 != "0.0.0.0"
    StrCpy $R9 "1"
    Return
  ${EndIf}
FunctionEnd

; Baixa e instala o WebView2 Bootstrapper usando curl.exe (ou PowerShell como fallback).
Function InstallWebView2
  InitPluginsDir
  StrCpy $R7 "$PLUGINSDIR\MicrosoftEdgeWebView2Setup.exe"

  ; Windows 10 1803+ inclui curl.exe nativo em System32/SysWOW64
  nsExec::ExecToStack `"$SYSDIR\curl.exe" -fsSL --retry 2 -o "$R7" "${WEBVIEW2_BOOTSTRAPPER_URL}"`
  Pop $R0
  Pop $R1

  ${If} $R0 != 0
  ${OrIfNot} ${FileExists} "$R7"
    ; Fallback via PowerShell (TLS 1.2)
    nsExec::ExecToStack `"$SYSDIR\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -ExecutionPolicy Bypass -Command "[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; Invoke-WebRequest -UseBasicParsing -Uri '${WEBVIEW2_BOOTSTRAPPER_URL}' -OutFile '$R7'"`
    Pop $R0
    Pop $R1
  ${EndIf}

  ${If} $R0 != 0
  ${OrIfNot} ${FileExists} "$R7"
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONSTOP "$(MSG_WV2_DL_FAIL)"
    ${EndIf}
    Abort
  ${EndIf}

  ExecWait `"$R7" /silent /install` $R0
  ${If} $R0 != 0
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONSTOP "$(MSG_WV2_EXEC_FAIL)"
    ${EndIf}
    Abort
  ${EndIf}

  Call CheckWebView2
  ${If} $R9 == ""
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONSTOP "$(MSG_WV2_STILL_MISSING)"
    ${EndIf}
    Abort
  ${EndIf}
FunctionEnd

; Garante que geminidesktop-go.exe nao esteja em execucao antes de sobrescrever.
Function EnsureAppNotRunning
  ${Do}
    nsExec::ExecToStack `"$SYSDIR\cmd.exe" /c tasklist /FI "IMAGENAME eq ${APP_EXE_NAME}" | find /I "${APP_EXE_NAME}" >nul`
    Pop $R0
    Pop $R1
    ${If} $R0 != 0
      ${ExitDo}
    ${EndIf}

    ${If} ${Silent}
      Abort
    ${EndIf}

    MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(MSG_APP_RUNNING)" IDCANCEL _cancel_running
  ${Loop}
  Return

_cancel_running:
  Abort "$(MSG_APP_RUNNING_ABORT)"
FunctionEnd

Function .onInit
  SetShellVarContext current

  !insertmacro MUI_LANGDLL_DISPLAY

  ${IfNot} ${RunningX64}
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONSTOP "$(ERR_WIN64)"
    ${EndIf}
    Abort
  ${EndIf}

  ${IfNot} ${AtLeastWin10}
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONSTOP "$(ERR_WIN10)"
    ${EndIf}
    Abort
  ${EndIf}

  Call CheckWebView2
  ${If} $R9 == ""
    ${If} ${Silent}
      Call InstallWebView2
    ${Else}
      MessageBox MB_YESNO|MB_ICONQUESTION "$(MSG_WV2_ASK)" IDYES _install_wv2
      MessageBox MB_OK|MB_ICONINFORMATION "$(MSG_WV2_DECLINED)"
      Abort
_install_wv2:
      Call InstallWebView2
    ${EndIf}
  ${EndIf}
FunctionEnd

; ----------------------------------------------------------------------------
; Secoes de instalacao
; ----------------------------------------------------------------------------
Section "$(SEC_APP_NAME)" SecApp
  SectionIn RO

  Call EnsureAppNotRunning

  SetOutPath "$INSTDIR"
  File "..\..\bin\${APP_EXE_NAME}"
  File "..\..\..\LICENSE"

  WriteUninstaller "$INSTDIR\Uninstall.exe"

  ; Atalho no Menu Iniciar
  CreateShortcut "$SMPROGRAMS\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE_NAME}"

  ; Registro App Paths (HKCU, sem admin)
  WriteRegStr HKCU "${APP_PATHS_REG_KEY}" "" "$INSTDIR\${APP_EXE_NAME}"
  WriteRegStr HKCU "${APP_PATHS_REG_KEY}" "Path" "$INSTDIR"

  ; Registro de Desinstalacao (Painel de Controle / Configuracoes -> Apps)
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "DisplayName" "${APP_NAME}"
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "DisplayVersion" "${APP_VERSION}"
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "Publisher" "${APP_PUBLISHER}"
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "URLInfoAbout" "${APP_URL}"
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "DisplayIcon" "$INSTDIR\${APP_EXE_NAME}"
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL_REG_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL_REG_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_REG_KEY}" "NoRepair" 1

  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINSTALL_REG_KEY}" "EstimatedSize" "$0"
SectionEnd

; Opcional (desmarcada por padrao, equivalente ao Flags: unchecked do .iss)
Section /o "$(SEC_DESKTOP_NAME)" SecDesktop
  CreateShortcut "$DESKTOP\${APP_NAME}.lnk" "$INSTDIR\${APP_EXE_NAME}"
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecApp} "$(SEC_APP_DESC)"
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "$(SEC_DESKTOP_DESC)"
!insertmacro MUI_FUNCTION_DESCRIPTION_END

; ----------------------------------------------------------------------------
; Desinstalacao
; ----------------------------------------------------------------------------
Function un.EnsureAppNotRunning
  ${Do}
    nsExec::ExecToStack `"$SYSDIR\cmd.exe" /c tasklist /FI "IMAGENAME eq ${APP_EXE_NAME}" | find /I "${APP_EXE_NAME}" >nul`
    Pop $R0
    Pop $R1
    ${If} $R0 != 0
      ${ExitDo}
    ${EndIf}

    ${If} ${Silent}
      Abort
    ${EndIf}

    MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(MSG_APP_RUNNING)" IDCANCEL _un_cancel_running
  ${Loop}
  Return

_un_cancel_running:
  Abort "$(MSG_APP_RUNNING_ABORT)"
FunctionEnd

Function un.onInit
  SetShellVarContext current
  !insertmacro MUI_UNGETLANGUAGE
FunctionEnd

Section "Uninstall"
  Call un.EnsureAppNotRunning

  Delete "$INSTDIR\${APP_EXE_NAME}"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\Uninstall.exe"

  ; Residuos do auto-updater in-place e logs espelhados ao lado do exe
  Delete "$INSTDIR\*.old"
  Delete "$INSTDIR\*.broken-*"
  Delete "$INSTDIR\*.updlock"
  Delete "$INSTDIR\*.tmp-*"
  Delete "$INSTDIR\geminidesktop.log"
  Delete "$INSTDIR\geminidesktop.log.old"

  ; Remove diretorio apenas se estiver vazio
  RMDir "$INSTDIR"

  ; Atalhos e registros
  Delete "$SMPROGRAMS\${APP_NAME}.lnk"
  Delete "$DESKTOP\${APP_NAME}.lnk"
  DeleteRegKey HKCU "${APP_PATHS_REG_KEY}"
  DeleteRegKey HKCU "${UNINSTALL_REG_KEY}"

  ; Preserva dados do usuario por padrao; pergunta apenas em modo interativo
  ${IfNot} ${Silent}
    MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "$(MSG_UNINST_DATA)" IDNO _keep_data
    ReadEnvStr $0 "USERPROFILE"
    ${If} $0 != ""
      RMDir /r "$0\.geminidesktop"
    ${EndIf}
    RMDir /r "$APPDATA\geminidesktop"
_keep_data:
  ${EndIf}
SectionEnd
