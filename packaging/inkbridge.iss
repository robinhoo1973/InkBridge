#ifndef AppVersion
  #define AppVersion "1.2.0"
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
UninstallDisplayIcon={app}\inkbridge-gui.exe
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
Source: "{#SourceDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[InstallDelete]
Type: files; Name: "{app}\inkbridge.py"
Type: files; Name: "{app}\inkbridge.sh"
Type: files; Name: "{app}\inkbridge.cmd"
Type: files; Name: "{app}\kws.py"
Type: files; Name: "{app}\kws.sh"
Type: files; Name: "{app}\kws.cmd"

[Icons]
Name: "{group}\InkBridge"; Filename: "{app}\inkbridge-gui.exe"; WorkingDir: "{app}"
Name: "{autodesktop}\InkBridge"; Filename: "{app}\inkbridge-gui.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Registry]
Root: HKA; Subkey: "Environment"; ValueType: expandsz; ValueName: "Path"; ValueData: "{olddata};{app}"; Check: NeedsAddPath(ExpandConstant('{app}'))

[Run]
Filename: "{app}\inkbridge-gui.exe"; Description: "启动 InkBridge"; Flags: nowait postinstall skipifsilent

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

procedure DeleteLegacyFiles(Base: string);
var
  Names: TArrayOfString;
  I: Integer;
begin
  Names := ['inkbridge.py', 'inkbridge.sh', 'inkbridge.cmd', 'kws.py', 'kws.sh', 'kws.cmd'];
  for I := 0 to GetArrayLength(Names) - 1 do
  begin
    DeleteFile(AddBackslash(Base) + Names[I]);
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
  begin
    DeleteLegacyFiles(ExpandConstant('{app}'));
    DeleteLegacyFiles(ExpandConstant('{localappdata}\Programs\InkBridge'));
  end;
end;
