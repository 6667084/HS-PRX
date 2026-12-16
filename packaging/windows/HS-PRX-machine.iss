; HS-PRX Machine-Wide & Windows Service Installer (Inno Setup 6)
; Installs into C:\Program Files\HS-PRX with administrator privileges, keeping binaries read-only
; to standard users so the HS-PRX Windows Service (SCM) meets strict privilege isolation.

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
AppId={{9A4C1F82-3E7D-4B55-8C21-6E0A7D3F512B}}
AppName=HS-PRX
AppVersion={#MyAppVersion}
AppVerName=HS-PRX v{#MyAppVersion} (Machine / Service)
AppPublisher=HS-PRX
AppPublisherURL=https://github.com/6667084/HS-PRX
AppSupportURL=https://github.com/6667084/HS-PRX/issues
DefaultDirName={autopf}\HS-PRX
DefaultGroupName=HS-PRX
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ChangesEnvironment=yes
CloseApplications=no
RestartApplications=no
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
SetupIconFile={#MyIconFile}
UninstallDisplayIcon={app}\HS-PRX-Desktop.exe
UninstallDisplayName=HS-PRX (机器级 / 系统服务版)
OutputDir={#MyOutputDir}
OutputBaseFilename=HS-PRX-{#MyAppVersion}-windows-{#MyArch}-machine-setup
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
Name: "addpath"; Description: "Add HS-PRX CLI (hs-prx.exe) to system PATH"; GroupDescription: "CLI:"
Name: "installservice"; Description: "Register and start HS-PRX Windows System Service (NT SERVICE\HS-PRX, auto-start at boot)"; GroupDescription: "Windows Service:"
Name: "installservicetun"; Description: "Grant LocalSystem privilege to HS-PRX Windows Service for Wintun TUN mode"; GroupDescription: "Windows Service:"; Flags: unchecked

[Files]
Source: "{#MyStageDir}\HS-PRX-Desktop.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\hs-prx.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\hs-prx-core.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\WebView2Loader.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\THIRD_PARTY_NOTICES.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MyStageDir}\install-meta-machine.json"; DestDir: "{app}"; DestName: "install-meta.json"; Flags: ignoreversion
Source: "{#MyStageDir}\rules\*.srs"; DestDir: "{app}\rules"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\HS-PRX"; Filename: "{app}\HS-PRX-Desktop.exe"; AppUserModelID: "HSPRX.Desktop"
Name: "{autodesktop}\HS-PRX"; Filename: "{app}\HS-PRX-Desktop.exe"; Tasks: desktopicon; AppUserModelID: "HSPRX.Desktop"

[Run]
Filename: "{app}\hs-prx.exe"; Parameters: "--scope system daemon install --system"; StatusMsg: "Registering HS-PRX Windows System Service..."; Tasks: installservice and not installservicetun; Flags: runhidden waituntilterminated skipifsilent
Filename: "{app}\hs-prx.exe"; Parameters: "--scope system daemon install --system --tun"; StatusMsg: "Registering HS-PRX Windows System Service (Wintun TUN)..."; Tasks: installservicetun; Flags: runhidden waituntilterminated skipifsilent

[UninstallRun]
Filename: "{app}\hs-prx.exe"; Parameters: "--scope system daemon uninstall --system"; RunOnceId: "UninstallHSPRXService"; Flags: runhidden waituntilterminated

[Code]
const
  SysEnvKey = 'SYSTEM\CurrentControlSet\Control\Session Manager\Environment';

var
  ServiceWasRunningBeforeUpgrade: Boolean;

function QueryServiceRunning(): Boolean;
var
  ResultCode: Integer;
begin
  Result := False;
  if Exec(ExpandConstant('{sys}\sc.exe'), 'query HS-PRX', '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
  begin
    if ResultCode = 0 then
    begin
      // Service exists; stop it cleanly if running and mark to restart after files replace.
      if Exec(ExpandConstant('{sys}\net.exe'), 'stop HS-PRX', '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
      begin
        if ResultCode = 0 then
          Result := True;
      end;
    end;
  end;
end;

procedure AddDirToSystemPath(Dir: string);
var
  OldPath, UpperOld, UpperDir, NewPath: string;
begin
  if not RegQueryStringValue(HKEY_LOCAL_MACHINE, SysEnvKey, 'Path', OldPath) then
    OldPath := '';
  UpperOld := ';' + UpperCase(OldPath) + ';';
  UpperDir := ';' + UpperCase(Dir) + ';';
  if Pos(UpperDir, UpperOld) > 0 then
    Exit;
  if (OldPath <> '') and (Copy(OldPath, Length(OldPath), 1) <> ';') then
    NewPath := OldPath + ';' + Dir
  else
    NewPath := OldPath + Dir;
  RegWriteExpandStringValue(HKEY_LOCAL_MACHINE, SysEnvKey, 'Path', NewPath);
end;

procedure RemoveDirFromSystemPath(Dir: string);
var
  OldPath, Part, OutPath, UpperDir: string;
  P: Integer;
begin
  if not RegQueryStringValue(HKEY_LOCAL_MACHINE, SysEnvKey, 'Path', OldPath) then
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
  RegWriteExpandStringValue(HKEY_LOCAL_MACHINE, SysEnvKey, 'Path', OutPath);
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  ResultCode: Integer;
begin
  if CurStep = ssInstall then
  begin
    ServiceWasRunningBeforeUpgrade := QueryServiceRunning();
  end
  else if CurStep = ssPostInstall then
  begin
    if WizardIsTaskSelected('addpath') then
      AddDirToSystemPath(ExpandConstant('{app}'));
    if ServiceWasRunningBeforeUpgrade then
      Exec(ExpandConstant('{sys}\net.exe'), 'start HS-PRX', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
    RemoveDirFromSystemPath(ExpandConstant('{app}'));
end;
