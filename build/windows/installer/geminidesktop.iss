; ============================================================================
; Gemini Desktop - Instalador Windows (Inno Setup 6.3+ / 7)
; ============================================================================
;
; Instalacao PER-USER (sem UAC), em %LOCALAPPDATA%\Programs\Gemini Desktop.
; Isso e proposital: o auto-update do app (internal/updater) substitui o .exe
; no proprio diretorio de instalacao. Instalar em Program Files exigiria
; elevacao a cada atualizacao e quebraria o fluxo silencioso atual.
;
; Gerar o instalador:
;   .\scripts\build-windows-installer.ps1
;   .\scripts\build-windows-installer.ps1 -Version 0.5.5 -SkipBuild
;   .\scripts\build-windows-installer.ps1 -Sign -SignCommand '"C:\...\signtool.exe" sign /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 $f'
;
; Ou diretamente:
;   ISCC.exe /DMyAppVersion=0.5.4 /DMyAppVersionNumeric=0.5.4.0 geminidesktop.iss
;
; Requisitos: Inno Setup 6.3+ ou 7 (winget install -e --id JRSoftware.InnoSetup)
; ============================================================================

#define MyAppName "Gemini Desktop"
#define MyAppExeName "geminidesktop-go.exe"
#define MyAppPublisher "GeminiDesktop"
#define MyAppURL "https://gemini.stivetec.com"
#define MyAppId "{{C7C1CB0A-DB04-4873-807D-9D3128ED4466}"

; Versao: passar /DMyAppVersion=x.y.z. O fallback abaixo so evita falha de
; compilacao quando o .iss e aberto direto no IDE.
#ifndef MyAppVersion
  #define MyAppVersion "0.5.5"
#endif

; Passado pelo build script (0.5.4 -> 0.5.4.0). Versoes "dev" caem em 0.0.0.0.
#ifndef MyAppVersionNumeric
  #define MyAppVersionNumeric "0.0.0.0"
#endif

[Setup]
AppId={#MyAppId}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppVerName={#MyAppName} {#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL={#MyAppURL}
AppSupportURL={#MyAppURL}
AppUpdatesURL={#MyAppURL}
AppComments=Cliente desktop ACP para agentes Gemini

; Per-user: {autopf} resolve para %LOCALAPPDATA%\Programs com lowest.
DefaultDirName={autopf}\{#MyAppName}
DefaultGroupName={#MyAppName}
DisableProgramGroupPage=yes
DisableDirPage=auto
UsePreviousAppDir=yes

; Nunca elevar. /ALLUSERS fica desabilitado de proposito.
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=

ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763

OutputDir=..\..\bin
OutputBaseFilename=GeminiDesktop-Setup-{#MyAppVersion}
SetupIconFile=..\icon.ico
UninstallDisplayIcon={app}\{#MyAppExeName}
UninstallDisplayName={#MyAppName} {#MyAppVersion}
LicenseFile=..\..\..\LICENSE

Compression=lzma2/ultra64
SolidCompression=yes
LZMAUseSeparateProcess=yes
WizardStyle=modern
SetupLogging=yes

; Fecha a instancia em execucao (o exe fica travado durante um update).
CloseApplications=yes
CloseApplicationsFilter={#MyAppExeName}
RestartApplications=no

VersionInfoCompany={#MyAppPublisher}
VersionInfoDescription={#MyAppName} Setup
VersionInfoProductName={#MyAppName}
VersionInfoProductVersion={#MyAppVersion}
VersionInfoVersion={#MyAppVersionNumeric}

#ifdef SignedBuild
SignTool=signtool
SignedUninstaller=yes
#endif

[Languages]
Name: "brazilianportuguese"; MessagesFile: "compiler:Languages\BrazilianPortuguese.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "..\..\bin\{#MyAppExeName}"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\App Paths\{#MyAppExeName}"; ValueType: string; ValueName: ""; ValueData: "{app}\{#MyAppExeName}"; Flags: uninsdeletekey
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\App Paths\{#MyAppExeName}"; ValueType: string; ValueName: "Path"; ValueData: "{app}"

[Run]
Filename: "{app}\{#MyAppExeName}"; Description: "{cm:LaunchProgram,{#StringChange(MyAppName, '&', '&&')}}"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; Residuos do auto-updater in-place (.old, .broken-*, .updlock, .tmp-*)
Type: files; Name: "{app}\*.old"
Type: files; Name: "{app}\*.broken-*"
Type: files; Name: "{app}\*.updlock"
Type: files; Name: "{app}\*.tmp-*"
; Log espelhado ao lado do executavel (internal/logger)
Type: files; Name: "{app}\geminidesktop.log"
Type: files; Name: "{app}\geminidesktop.log.old"
Type: dirifempty; Name: "{app}"

[Code]
const
  WebView2ClientKey =
    'SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';
  WebView2BootstrapperUrl = 'https://go.microsoft.com/fwlink/p/?LinkId=2124703';
  WebView2DownloadPage =
    'https://developer.microsoft.com/microsoft-edge/webview2/';

{ Retorna a versao do WebView2 Runtime instalado, ou '' se ausente. }
function WebView2Version(): String;
var
  V: String;
begin
  Result := '';
  V := '';

  if RegQueryStringValue(HKCU, WebView2ClientKey, 'pv', V) and
     (V <> '') and (V <> '0.0.0.0') then
  begin
    Result := V;
    Exit;
  end;

  if RegQueryStringValue(HKLM32, WebView2ClientKey, 'pv', V) and
     (V <> '') and (V <> '0.0.0.0') then
  begin
    Result := V;
    Exit;
  end;

  if RegQueryStringValue(HKLM64, WebView2ClientKey, 'pv', V) and
     (V <> '') and (V <> '0.0.0.0') then
    Result := V;
end;

function UsePortuguese(): Boolean;
begin
  { Em InitializeSetup o dialogo de idioma ainda nao rodou; assume PT-BR. }
  Result := (ActiveLanguage = '') or (ActiveLanguage = 'brazilianportuguese');
end;

function L(PT, EN: String): String;
begin
  if UsePortuguese() then
    Result := PT
  else
    Result := EN;
end;

function OnDownloadProgress(const Url, FileName: String;
  const Progress, ProgressMax: Int64): Boolean;
begin
  Result := True;
end;

{ Baixa e instala o WebView2 Runtime silenciosamente. }
function InstallWebView2(): Boolean;
var
  Bootstrapper: String;
  ResultCode: Integer;
  Downloaded: Boolean;
begin
  Result := False;
  Downloaded := False;

  try
    { Chamada como statement: o tipo de retorno varia entre Inno 6.x e 7.x. }
    DownloadTemporaryFile(WebView2BootstrapperUrl,
      'MicrosoftEdgeWebView2Setup.exe', '', @OnDownloadProgress);
    Downloaded := True;
  except
    Log('Falha ao baixar WebView2: ' + GetExceptionMessage);
    Downloaded := False;
  end;

  if not Downloaded then
  begin
    MsgBox(L(
      'Nao foi possivel baixar o instalador do WebView2.' + #13#10 +
      'Verifique sua conexao e tente novamente, ou instale manualmente: ' +
      WebView2DownloadPage,
      'Could not download the WebView2 installer.' + #13#10 +
      'Check your connection and try again, or install it manually: ' +
      WebView2DownloadPage), mbError, MB_OK);
    Exit;
  end;

  Bootstrapper := ExpandConstant('{tmp}\MicrosoftEdgeWebView2Setup.exe');
  if not FileExists(Bootstrapper) then
  begin
    MsgBox(L('Arquivo do WebView2 nao encontrado apos o download.',
             'WebView2 installer not found after download.'), mbError, MB_OK);
    Exit;
  end;

  if not Exec(Bootstrapper, '/silent /install', '', SW_SHOW,
              ewWaitUntilTerminated, ResultCode) then
  begin
    MsgBox(L('Falha ao executar o instalador do WebView2.',
             'Failed to run the WebView2 installer.'), mbError, MB_OK);
    Exit;
  end;

  if ResultCode <> 0 then
  begin
    MsgBox(L(
      'O instalador do WebView2 terminou com codigo ' + IntToStr(ResultCode) + '.' + #13#10 +
      'Se a instalacao foi cancelada no UAC, tente novamente.',
      'The WebView2 installer exited with code ' + IntToStr(ResultCode) + '.' + #13#10 +
      'If installation was cancelled at UAC, please try again.'), mbError, MB_OK);
    Exit;
  end;

  Result := WebView2Version() <> '';
end;

function InitializeSetup(): Boolean;
var
  Answer: Integer;
begin
  Result := False;

  if WebView2Version() <> '' then
  begin
    Result := True;
    Exit;
  end;

  Answer := MsgBox(L(
    'O Gemini Desktop usa o Microsoft Edge WebView2 para renderizar a interface.' + #13#10 + #13#10 +
    'O WebView2 nao foi encontrado neste computador. Deseja baixar e instalar agora?' + #13#10 +
    '(download de ~2 MB; o runtime ocupa ~100 MB e pode solicitar confirmacao do Windows)',
    'Gemini Desktop uses the Microsoft Edge WebView2 runtime to render its interface.' + #13#10 + #13#10 +
    'WebView2 was not found on this computer. Do you want to download and install it now?' + #13#10 +
    '(~2 MB download; the runtime uses ~100 MB and may ask for Windows confirmation)'),
    mbConfirmation, MB_YESNO);

  if Answer <> IDYES then
  begin
    MsgBox(L(
      'Sem o WebView2 o aplicativo nao inicia.' + #13#10 +
      'Instale manualmente e execute este instalador novamente: ' + WebView2DownloadPage,
      'The application cannot start without WebView2.' + #13#10 +
      'Install it manually and run this installer again: ' + WebView2DownloadPage),
      mbInformation, MB_OK);
    Exit;
  end;

  if not InstallWebView2() then
  begin
    MsgBox(L(
      'O WebView2 continua indisponivel. Instale manualmente e execute este instalador novamente: ' +
      WebView2DownloadPage,
      'WebView2 is still unavailable. Install it manually and run this installer again: ' +
      WebView2DownloadPage), mbError, MB_OK);
    Exit;
  end;

  Result := True;
end;

{ Retorna True se o processo do app estiver rodando (inclusive minimizado na bandeja). }
function AppIsRunning(): Boolean;
var
  ResultCode: Integer;
begin
  Result := False;
  if Exec(ExpandConstant('{cmd}'),
    '/c tasklist /FI "IMAGENAME eq {#MyAppExeName}" | find /I "{#MyAppExeName}" >nul',
    '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
    Result := (ResultCode = 0);
end;

{ Garante que o exe nao esteja travado antes de sobrescrever. O fechamento
  padrao do app apenas oculta a janela, entao o Restart Manager pode falhar. }
function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  while AppIsRunning() do
  begin
    if WizardSilent then
    begin
      Result := 'Gemini Desktop is running. Close it and run Setup again.';
      Exit;
    end;

    if MsgBox(L(
      'O Gemini Desktop esta em execucao.' + #13#10 + #13#10 +
      'Feche o aplicativo (inclusive pelo icone na bandeja do sistema) e clique em Repetir.' + #13#10 +
      'Seus dados e conversas nao serao afetados.',
      'Gemini Desktop is running.' + #13#10 + #13#10 +
      'Close the application (including the tray icon) and click Retry.' + #13#10 +
      'Your data and conversations will not be affected.'),
      mbError, MB_RETRYCANCEL) = IDCANCEL then
    begin
      Result := L('Instalacao cancelada: feche o Gemini Desktop e execute o instalador novamente.',
                  'Installation cancelled: close Gemini Desktop and run Setup again.');
      Exit;
    end;
  end;
end;

{ O desinstalador preserva os dados por padrao. Em modo silencioso nunca apaga. }
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Answer: Integer;
begin
  if CurUninstallStep <> usPostUninstall then
    Exit;
  if UninstallSilent then
    Exit;

  Answer := MsgBox(L(
    'Deseja remover tambem seus dados do Gemini Desktop?' + #13#10 + #13#10 +
    'Isso apaga conversas, configuracoes, anexos e logs em:' + #13#10 +
    '  %USERPROFILE%\.geminidesktop' + #13#10 +
    '  %APPDATA%\geminidesktop' + #13#10 + #13#10 +
    'Escolha "Nao" para manter tudo para uma futura reinstalacao.',
    'Do you also want to remove your Gemini Desktop data?' + #13#10 + #13#10 +
    'This deletes conversations, settings, attachments and logs in:' + #13#10 +
    '  %USERPROFILE%\.geminidesktop' + #13#10 +
    '  %APPDATA%\geminidesktop' + #13#10 + #13#10 +
    'Choose "No" to keep everything for a future reinstall.'),
    mbConfirmation, MB_YESNO or MB_DEFBUTTON2);

  if Answer = IDYES then
  begin
    DelTree(ExpandConstant('{userprofile}\.geminidesktop'), True, True, True);
    DelTree(ExpandConstant('{userappdata}\geminidesktop'), True, True, True);
  end;
end;
