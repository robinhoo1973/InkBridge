#ifndef AppVersion
  #define AppVersion "0.1.0"
#endif
#ifndef BuildNumber
  #define BuildNumber "1"
#endif
#ifndef SourceDir
  #define SourceDir "."
#endif
#ifndef OutputDir
  #define OutputDir "dist"
#endif
#ifndef OutputBaseFilename
  #define OutputBaseFilename "inkbridge-setup"
#endif
#ifndef IconFile
  #define IconFile "assets/inkbridge.ico"
#endif

[Setup]
AppId={{2F6B0F4C-9A1E-4A9D-9D0A-6D3D8F4B7C11}
AppName=InkBridge
AppVersion={#AppVersion}
AppVerName=InkBridge {#AppVersion}-r{#BuildNumber}
AppPublisher=InkBridge
AppPublisherURL=https://github.com/robinhoo1973/InkBridge
AppSupportURL=https://github.com/robinhoo1973/InkBridge/issues
DefaultDirName={autopf}\InkBridge
DefaultGroupName=InkBridge
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
OutputDir={#OutputDir}
OutputBaseFilename={#OutputBaseFilename}
SetupIconFile={#IconFile}
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
ChangesEnvironment=yes
UninstallDisplayIcon={app}\inkbridge.exe
CloseApplications=yes
RestartApplications=no
SetupLogging=yes
VersionInfoVersion={#AppVersion}.0
VersionInfoProductName=InkBridge
VersionInfoDescription=InkBridge installer

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "附加任务:"; Flags: unchecked

[Files]
Source: "{#SourceDir}\inkbridge.exe"; DestDir: "{app}"; Flags: ignoreversion
; The release archive ships these; keep the MIT notice with the installed copy
; and refresh build-info.json so versioninfo.Load does not read a stale file.
Source: "{#SourceDir}\build-info.json"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist
Source: "{#SourceDir}\README.md"; DestDir: "{app}"; Flags: ignoreversion skipifsourcedoesntexist

[InstallDelete]
Type: files; Name: "{app}\inkbridge.*"
Type: files; Name: "{app}\inkbridge-gui.exe"
Type: files; Name: "{app}\kws.*"
Type: files; Name: "{app}\kws-installed.cmd"
; A setup from a source tree without build-info.json must not leave the
; previous release's version file behind.
Type: files; Name: "{app}\build-info.json"
; version.txt is from older installs; version.Load lets it override build-info.json.
Type: files; Name: "{app}\version.txt"
; Older per-user installs are not covered by an all-users/custom
; {app}; remove their launchers so the previous runtime cannot run from PATH.
Type: files; Name: "{localappdata}\Programs\InkBridge\inkbridge.py"
Type: files; Name: "{localappdata}\Programs\InkBridge\inkbridge.sh"
Type: files; Name: "{localappdata}\Programs\InkBridge\inkbridge.cmd"
Type: files; Name: "{localappdata}\Programs\InkBridge\kws.py"
Type: files; Name: "{localappdata}\Programs\InkBridge\kws.sh"
Type: files; Name: "{localappdata}\Programs\InkBridge\kws.cmd"
Type: files; Name: "{localappdata}\Programs\InkBridge\kws-installed.cmd"
Type: files; Name: "{localappdata}\Programs\InkBridge\version.txt"
; Old per-user binaries (console CLI and the previous -gui name) must not
; shadow the all-users copy through PATH order.
Type: files; Name: "{localappdata}\Programs\InkBridge\inkbridge.exe"
Type: files; Name: "{localappdata}\Programs\InkBridge\inkbridge-gui.exe"

[Icons]
Name: "{group}\InkBridge"; Filename: "{app}\inkbridge.exe"; WorkingDir: "{app}"; AppUserModelID: "com.robinhoo.inkbridge"
Name: "{autodesktop}\InkBridge"; Filename: "{app}\inkbridge.exe"; WorkingDir: "{app}"; Tasks: desktopicon; AppUserModelID: "com.robinhoo.inkbridge"

[Registry]
Root: HKA; Subkey: "Environment"; ValueType: expandsz; ValueName: "Path"; ValueData: "{olddata};{app}"; Check: NeedsAddPath(ExpandConstant('{app}'))

[Run]
Filename: "{app}\inkbridge.exe"; Description: "启动 InkBridge"; Flags: nowait postinstall skipifsilent

[Code]
function NeedsAddPath(Param: string): boolean;
var
  OrigPath: string;
begin
  if not RegQueryStringValue(HKA, 'Environment', 'Path', OrigPath) then
  begin
    Result := True;
    exit;
  end;
  Result := Pos(';' + Uppercase(Param) + ';', ';' + Uppercase(OrigPath) + ';') = 0;
end;
