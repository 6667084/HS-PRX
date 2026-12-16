; HS-PRX Per-User Windows Installer (Inno Setup 6)
; Installs to %LOCALAPPDATA%\Programs\HS-PRX without requiring UAC / administrator privileges.

#ifndef MyAppVersion
  #define MyAppVersion "1.16.0"
#endif
#ifndef MyArch
  #define MyArch "amd64"
#endif
#ifndef MyStageDir
  #define MyStageDir "..\..\dist\win-stage-amd64"
#endif
#ifndef MyOutputDir
  #define MyOutputDir "..\..\dist"
#endif
#ifndef MyIconFile
  #define MyIconFile "..\..\dist\win-res-amd64\hs-prx.ico"
#endif

[Setup]
AppId={{7D8E2A41-6B9F-4C32-A19E-5F2B8D4C901A}}
AppName=HS-PRX
AppVersion={#MyAppVersion}
AppVerName=HS-PRX v{#MyAppVersion}
AppPublisher=HS-PRX
AppPublisherURL=https://github.com/6667084/HS-PRX
AppSupportURL=https://github.com/6667084/HS-PRX/issues
DefaultDirName={autopf}\HS-PRX
DefaultGroupName=HS-PRX
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=commandline
ChangesEnvironment=yes
CloseApplications=no
RestartApplications=no
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
SetupIconFile={#MyIconFile}
UninstallDisplayIcon={app}\HS-PRX-Desktop.exe
UninstallDisplayName=HS-PRX (个人版)
OutputDir={#MyOutputDir}
OutputBaseFilename=HS-PRX-{#MyAppVersion}-windows-{#MyArch}-setup
#if MyArch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut for HS-PRX"; GroupDescription: "Shortcuts:"; Flags: unchecked
Name: "addpath"; Description: "Add HS-PRX CLI (hs-prx.exe) to current user PATH"; GroupDescription: "CLI:"
Name: "autostart"; Description: "Launch HS-PRX minimized in system tray on Windows sign-in"; GroupDescription: "Startup:"; Flags: unchecked

[Files]
Source: "{#MyStageDir}\HS-PRX-Desktop.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\hs-prx.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\hs-prx-core.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\WebView2Loader.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\THIRD_PARTY_NOTICES.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\install-meta-user.json"; DestDir: "{app}"; DestName: "install-meta.json"; Flags: ignoreversion
Source: "{#MyStageDir}\rules\*.srs"; DestDir: "{app}\rules"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\HS-PRX"; Filename: "{app}\HS-PRX-Desktop.exe"; AppUserModelID: "HSPRX.Desktop"
Name: "{autodesktop}\HS-PRX"; Filename: "{app}\HS-PRX-Desktop.exe"; Tasks: desktopicon; AppUserModelID: "HSPRX.Desktop"

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "HS-PRX"; ValueData: """{app}\HS-PRX-Desktop.exe"" app --minimized"; Tasks: autostart; Flags: uninsdeletevalue

[Run]
Filename: "{app}\HS-PRX-Desktop.exe"; Description: "Launch HS-PRX"; Flags: nowait postinstall skipifsilent

[Code]
const
  EnvKey = 'Environment';

procedure AddDirToUserPath(Dir: string);
var
  OldPath, UpperOld, UpperDir, NewPath: string;
begin
  if not RegQueryStringValue(HKEY_CURRENT_USER, EnvKey, 'Path', OldPath) then
    OldPath := '';
  UpperOld := ';' + UpperCase(OldPath) + ';';
  UpperDir := ';' + UpperCase(Dir) + ';';
  if Pos(UpperDir, UpperOld) > 0 then
    Exit;
  if (OldPath <> '') and (Copy(OldPath, Length(OldPath), 1) <> ';') then
    NewPath := OldPath + ';' + Dir
  else
    NewPath := OldPath + Dir;
  RegWriteExpandStringValue(HKEY_CURRENT_USER, EnvKey, 'Path', NewPath);
end;

procedure RemoveDirFromUserPath(Dir: string);
var
  OldPath, Part, OutPath, UpperDir: string;
  P: Integer;
begin
  if not RegQueryStringValue(HKEY_CURRENT_USER, EnvKey, 'Path', OldPath) then
    Exit;
  UpperDir := UpperCase(Dir);
  OutPath := '';
  while OldPath <> '' do
  begin
    P := Pos(';', OldPath);
    if P > 0 then
    begin
      Part := Copy(OldPath, 1, P - 1);
      Delete(OldPath, 1, P);
    end
    else
    begin
      Part := OldPath;
      OldPath := '';
    end;
    if (Part <> '') and (UpperCase(Part) <> UpperDir) then
    begin
      if OutPath <> '' then
        OutPath := OutPath + ';';
      OutPath := OutPath + Part;
    end;
  end;
  RegWriteExpandStringValue(HKEY_CURRENT_USER, EnvKey, 'Path', OutPath);
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if (CurStep = ssPostInstall) and WizardIsTaskSelected('addpath') then
    AddDirToUserPath(ExpandConstant('{app}'));
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
    RemoveDirFromUserPath(ExpandConstant('{app}'));
end;
