; CloudFerry for Windows (spec docs/specs/13-windows.md, "Installer and updates").
; Built by build.ps1, which defines AppVersion (1.2.0 or 1.2.0-rc1), FileVersion
; (1.2.0), Source (the folder with the files) and Root (the repository).
;
; Per user, no administrator. The programs are replaced in PrepareToInstall, all
; or none, before Setup records anything:
;   1. the app is asked to quit and the background program to stop (never killed);
;   2. the new files go to {app}\new and onto the disk, copies of the old ones
;      to {app}\old;
;   3. with {app}\update.pending written, each new file is renamed over its old one.
; A file that cannot be replaced brings the old set back. If the computer stops in
; the middle, update.pending stays: the app and "cloudferry run" then start no
; background program, and say so, until the setup has run again.

[Setup]
AppId={{1BA1DCFF-CA40-4B61-876E-119D89C709C3}
AppName=CloudFerry
AppVersion={#AppVersion}
AppVerName=CloudFerry {#AppVersion}
AppPublisher=CloudFerry
AppPublisherURL=https://github.com/ArkanArsalan/CloudFerry
AppSupportURL=https://github.com/ArkanArsalan/CloudFerry/issues
AppUpdatesURL=https://github.com/ArkanArsalan/CloudFerry/releases
VersionInfoVersion={#FileVersion}
VersionInfoProductTextVersion={#AppVersion}
; The app looks for itself in this folder (internal/platform/windows), so there
; is no other one to choose.
DefaultDirName={localappdata}\Programs\CloudFerry
DisableDirPage=yes
UsePreviousAppDir=no
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64os
ArchitecturesInstallIn64BitMode=x64os
MinVersion=10.0.17763
OutputBaseFilename=CloudFerry-Setup-{#AppVersion}
SetupIconFile={#Root}\app\build\windows\icon.ico
UninstallDisplayIcon={app}\cloudferry-app.exe
UninstallDisplayName=CloudFerry
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
SetupLogging=yes
; Windows' Restart Manager would force programs to close.
CloseApplications=no
RestartApplications=no

[Messages]
UninstalledAll=%1 was removed.%n%nYour synced files are still in their folders. Settings, sign-ins and the trash are still in %%LOCALAPPDATA%%\CloudFerry (the trash in data\trash), and the key of the sign-ins is in Windows Credential Manager.
UninstalledMost=%1 was removed, but its folder is still in use and stays until you sign out of Windows.%n%nYour synced files are still in their folders. Settings, sign-ins and the trash are still in %%LOCALAPPDATA%%\CloudFerry (the trash in data\trash), and the key of the sign-ins is in Windows Credential Manager.

[Dirs]
Name: "{app}"; Flags: uninsalwaysuninstall

[Files]
; Nothing is copied by Setup itself: see PrepareToInstall.
Source: "{#Source}\rclone.exe"; Flags: dontcopy
Source: "{#Source}\rclone-COPYING.txt"; Flags: dontcopy
Source: "{#Source}\LICENSE.txt"; Flags: dontcopy
Source: "{#Source}\THIRD-PARTY-LICENSES.md"; Flags: dontcopy
Source: "{#Source}\cloudferry.exe"; Flags: dontcopy
Source: "{#Source}\cloudferry-app.exe"; Flags: dontcopy
Source: "{#Source}\MicrosoftEdgeWebview2Setup.exe"; Flags: dontcopy

[Icons]
Name: "{autoprograms}\CloudFerry"; Filename: "{app}\cloudferry-app.exe"; WorkingDir: "{app}"

[Run]
Filename: "{app}\cloudferry-app.exe"; Description: "Start CloudFerry"; Flags: postinstall nowait skipifsilent; WorkingDir: "{app}"

[UninstallDelete]
Type: files; Name: "{app}\rclone.exe"
Type: files; Name: "{app}\rclone-COPYING.txt"
Type: files; Name: "{app}\LICENSE.txt"
Type: files; Name: "{app}\THIRD-PARTY-LICENSES.md"
Type: files; Name: "{app}\cloudferry.exe"
Type: files; Name: "{app}\cloudferry-app.exe"
Type: files; Name: "{app}\update.pending"
Type: filesandordirs; Name: "{app}\new"
Type: filesandordirs; Name: "{app}\old"
; Downloaded updates (app/update.go).
Type: filesandordirs; Name: "{localappdata}\cloudferry-app"

[Code]
const
  UninstallKey = 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{1BA1DCFF-CA40-4B61-876E-119D89C709C3}_is1';
  RunKey = 'Software\Microsoft\Windows\CurrentVersion\Run';
  ApprovedKey = 'Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run';
  WebView2Key = 'Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';
  // Wails' single instance lock of the app, and the two of app/internal/update.
  AppMutex = 'wails-app-io.github.arkanarsalan.cloudferry.app-sim';
  SetupMutex = 'CloudFerry-setup';
  InstallingMutex = 'CloudFerry-installing';
  MoveReplaceThrough = 9; // MOVEFILE_REPLACE_EXISTING or MOVEFILE_WRITE_THROUGH

var
  InstallingHandle: THandle;
  Announced, NewInstall, AppRan, DaemonRan, Replaced: Boolean;

function CreateMutexW(Attributes: Cardinal; InitialOwner: BOOL; Name: String): THandle;
  external 'CreateMutexW@kernel32.dll stdcall';
function CloseHandle(Handle: THandle): BOOL;
  external 'CloseHandle@kernel32.dll stdcall';
function MoveFileExW(Existing, Target: String; Flags: Cardinal): BOOL;
  external 'MoveFileExW@kernel32.dll stdcall';
function CreateFileW(Name: String; Access, Share, Security, Disposition, Attributes, Template: Cardinal): Integer;
  external 'CreateFileW@kernel32.dll stdcall';
function FlushFileBuffers(Handle: Integer): BOOL;
  external 'FlushFileBuffers@kernel32.dll stdcall';
function CloseFile(Handle: Integer): BOOL;
  external 'CloseHandle@kernel32.dll stdcall';

// The programs and their licenses. The app is last: it is the one that reports
// a replacement that was cut off.
function ProgramFiles(): TArrayOfString;
begin
  SetArrayLength(Result, 6);
  Result[0] := 'rclone.exe';
  Result[1] := 'rclone-COPYING.txt';
  Result[2] := 'LICENSE.txt';
  Result[3] := 'THIRD-PARTY-LICENSES.md';
  Result[4] := 'cloudferry.exe';
  Result[5] := 'cloudferry-app.exe';
end;

function InstallDir(): String;
begin
  Result := ExpandConstant('{localappdata}\Programs\CloudFerry');
end;

procedure HoldInstalling();
begin
  if InstallingHandle = 0 then
    InstallingHandle := CreateMutexW(0, False, InstallingMutex);
end;

procedure ReleaseInstalling();
begin
  if InstallingHandle <> 0 then
    CloseHandle(InstallingHandle);
  InstallingHandle := 0;
end;

function Pad(S: String): String;
begin
  while Length(S) < 6 do
    S := '0' + S;
  Result := S;
end;

// VersionKey gives a text that sorts as versions do: 1.2.0-rc1 before 1.2.0.
function VersionKey(V: String): String;
var
  I, N: Integer;
  RC: String;
begin
  RC := '999999';
  I := Pos('-rc', V);
  if I > 0 then begin
    RC := Copy(V, I + 3, Length(V));
    V := Copy(V, 1, I - 1);
  end;
  Result := '';
  V := V + '.';
  for N := 1 to 3 do begin
    I := Pos('.', V);
    Result := Result + Pad(Copy(V, 1, I - 1));
    Delete(V, 1, I);
  end;
  Result := Result + Pad(RC);
end;

// CloseApp asks the running app to quit and waits until it is gone. The app is
// never killed.
function CloseApp(): Boolean;
var
  I, Code: Integer;
  Exe: String;
begin
  Exe := ExpandConstant('{app}\cloudferry-app.exe');
  for I := 0 to 300 do begin
    if not CheckForMutexes(AppMutex) then begin
      Result := True;
      exit;
    end;
    // Again every 10 seconds: an app that only starts does not listen yet. Not
    // waited for, because an app that hangs would hold this one too.
    if ((I mod 50) = 0) and FileExists(Exe) then
      Exec(Exe, '--quit', '', SW_HIDE, ewNoWait, Code);
    Sleep(200);
  end;
  Result := False;
end;

function RunDaemonProgram(Params: String): Boolean;
var
  Code: Integer;
begin
  Result := Exec(ExpandConstant('{app}\cloudferry.exe'), Params, '', SW_HIDE, ewWaitUntilTerminated, Code);
  if Result then
    Result := Code = 0;
  Log(Format('cloudferry %s: exit code %d', [Params, Code]));
end;

function DaemonRuns(): Boolean;
var
  Code, I: Integer;
  Output: TExecOutput;
begin
  Result := False;
  if not FileExists(ExpandConstant('{app}\cloudferry.exe')) then
    exit;
  if not ExecAndCaptureOutput(ExpandConstant('{app}\cloudferry.exe'), 'service status', '', SW_HIDE, ewWaitUntilTerminated, Code, Output) then
    exit;
  for I := 0 to GetArrayLength(Output.StdOut) - 1 do
    if Pos('running: yes', Output.StdOut[I]) = 1 then
      Result := True;
end;

// "service stop" returns when the process of the background program has ended.
function StopDaemon(): Boolean;
begin
  Result := True;
  if FileExists(ExpandConstant('{app}\cloudferry.exe')) then
    Result := RunDaemonProgram('service stop');
end;

procedure DeleteStaging();
begin
  DelTree(ExpandConstant('{app}\new'), True, True, True);
  DelTree(ExpandConstant('{app}\old'), True, True, True);
end;

// MoveOver renames a file over another, which is one step for Windows. A virus
// scanner may hold a new file for a moment, and a program that just ended its own.
function MoveOver(Source, Target: String): Boolean;
var
  I: Integer;
begin
  for I := 1 to 50 do begin
    if MoveFileExW(Source, Target, MoveReplaceThrough) then begin
      Result := True;
      exit;
    end;
    Sleep(200);
  end;
  Result := False;
end;

// Flush puts the data of a file on the disk. A rename is safe against a power
// cut by itself, but not what a new file holds.
function Flush(Path: String): Boolean;
var
  Handle: Integer;
begin
  // GENERIC_WRITE, shared with everyone, OPEN_EXISTING.
  Handle := CreateFileW(Path, $40000000, 7, 0, 3, 0, 0);
  Result := Handle <> -1;
  if not Result then
    exit;
  Result := FlushFileBuffers(Handle);
  CloseFile(Handle);
end;

// StageFiles writes the new files and keeps a copy of each old one.
function StageFiles(Names: TArrayOfString): Boolean;
var
  I: Integer;
  App, Name: String;
begin
  App := ExpandConstant('{app}');
  Result := ForceDirectories(App + '\new') and ForceDirectories(App + '\old');
  for I := 0 to GetArrayLength(Names) - 1 do begin
    if not Result then
      exit;
    Name := Names[I];
    try
      ExtractTemporaryFile(Name);
      Result := CopyFile(ExpandConstant('{tmp}\') + Name, App + '\new\' + Name, False);
      if Result then
        Result := Flush(App + '\new\' + Name);
      DeleteFile(ExpandConstant('{tmp}\') + Name);
    except
      Log(GetExceptionMessage);
      Result := False;
    end;
    if Result and FileExists(App + '\' + Name) then
      Result := CopyFile(App + '\' + Name, App + '\old\' + Name, False);
  end;
end;

// PutBack restores the first Count files; a file that was not there is removed.
function PutBack(Names: TArrayOfString; Count: Integer): Boolean;
var
  I: Integer;
  App: String;
  Done: Boolean;
begin
  App := ExpandConstant('{app}');
  Result := True;
  for I := 0 to Count - 1 do begin
    if FileExists(App + '\old\' + Names[I]) then
      Done := MoveOver(App + '\old\' + Names[I], App + '\' + Names[I])
    else
      Done := DeleteFile(App + '\' + Names[I]);
    if not Done then
      Result := False;
  end;
end;

// RemoveMarker removes update.pending, which alone blocks syncing. Another
// program, such as a virus scanner, may hold it for a moment.
procedure RemoveMarker();
var
  I: Integer;
  Marker: String;
begin
  Marker := ExpandConstant('{app}\update.pending');
  for I := 1 to 50 do begin
    if DeleteFile(Marker) or not FileExists(Marker) then
      exit;
    Sleep(200);
  end;
  Log('cannot delete update.pending: nothing syncs until the setup has run again');
end;

// Forget removes what a replacement left, after the old set is back. After an
// earlier one that was cut off, the marker and the waiting files stay: the set
// is still mixed, and the app goes on saying so.
procedure Forget(Mixed: Boolean);
begin
  if Mixed then
    exit;
  RemoveMarker();
  DeleteStaging();
end;

// ReplacePrograms returns '' when the new set is in place, else why it is not.
function ReplacePrograms(): String;
var
  I: Integer;
  App: String;
  Names: TArrayOfString;
  Ready, Mixed: Boolean;
begin
  Result := '';
  App := ExpandConstant('{app}');
  Names := ProgramFiles();
  Mixed := FileExists(App + '\update.pending');
  if not Mixed then
    DeleteStaging();
  Ready := StageFiles(Names);
  if Ready then
    Ready := SaveStringToFile(App + '\update.pending', '{#AppVersion}', False);
  if not Ready then begin
    Forget(Mixed);
    RemoveDir(App); // only if it is empty
    Result := 'CloudFerry could not be written to this computer, so nothing was changed. Check the free disk space and run the setup again.';
    exit;
  end;
  for I := 0 to GetArrayLength(Names) - 1 do begin
    if not MoveOver(App + '\new\' + Names[I], App + '\' + Names[I]) then begin
      Log('cannot replace ' + Names[I]);
      if PutBack(Names, I) then begin
        Forget(Mixed);
        Result := 'A file of CloudFerry is in use, so nothing was changed. Sign out of Windows and in again, then run the setup again.';
      end else
        Result := 'CloudFerry was only partly updated. Sign out of Windows and in again, then run the setup again.';
      exit;
    end;
  end;
  RemoveMarker();
  DeleteStaging();
end;

function InitializeSetup(): Boolean;
var
  Installed: String;
begin
  Result := False;
  if CheckForMutexes(SetupMutex) then begin
    SuppressibleMsgBox('CloudFerry Setup is already running.', mbError, MB_OK, IDOK);
    exit;
  end;
  NewInstall := not RegQueryStringValue(HKCU, UninstallKey, 'DisplayVersion', Installed);
  if not NewInstall then
    if CompareStr(VersionKey(Installed), VersionKey('{#AppVersion}')) > 0 then begin
      SuppressibleMsgBox(FmtMessage('A newer version of CloudFerry (%1) is already installed. This setup would install the older version %2, so it changes nothing.', [Installed, '{#AppVersion}']), mbError, MB_OK, IDOK);
      exit;
    end;
  // The app that started this setup waits for this mutex, then quits.
  CreateMutex(SetupMutex);
  Announced := True;
  Result := True;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  // /DIR= would choose another folder.
  if CompareText(ExpandConstant('{app}'), InstallDir()) <> 0 then begin
    Result := 'CloudFerry can only be installed in ' + InstallDir() + '.';
    exit;
  end;
  HoldInstalling(); // from here a click on CloudFerry starts nothing
  AppRan := CheckForMutexes(AppMutex) or AppRan;
  DaemonRan := DaemonRuns() or DaemonRan;
  if not CloseApp() then
    Result := 'CloudFerry is still open, so nothing was changed. Quit it from its icon in the taskbar, then run the setup again.'
  else if not StopDaemon() then
    Result := 'CloudFerry''s background program did not stop, so nothing was changed. Sign out of Windows and in again, then run the setup again.'
  else
    Result := ReplacePrograms();
  Replaced := Result = '';
  if not Replaced then begin
    Log(Result);
    ReleaseInstalling();
  end;
end;

function HasWebView2(): Boolean;
var
  Version: String;
begin
  Result := RegQueryStringValue(HKLM32, 'SOFTWARE\' + WebView2Key, 'pv', Version) and (Version <> '') and (Version <> '0.0.0.0');
  if not Result then
    Result := RegQueryStringValue(HKCU, 'Software\' + WebView2Key, 'pv', Version) and (Version <> '') and (Version <> '0.0.0.0');
end;

procedure InstallWebView2();
var
  Code: Integer;
begin
  if HasWebView2() then
    exit;
  ExtractTemporaryFile('MicrosoftEdgeWebview2Setup.exe');
  Exec(ExpandConstant('{tmp}\MicrosoftEdgeWebview2Setup.exe'), '/silent /install', '', SW_HIDE, ewWaitUntilTerminated, Code);
  if not HasWebView2() then
    SuppressibleMsgBox('CloudFerry is installed, but Microsoft''s WebView2 could not be installed, so the CloudFerry window cannot open. Connect to the internet and run this setup again.', mbError, MB_OK, IDOK);
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep <> ssPostInstall then
    exit;
  ReleaseInstalling(); // the programs are complete: "Start CloudFerry" may run
  InstallWebView2();
  // Only a new install switches "start when I sign in" on; an update never
  // touches the choice. Through the program, because an earlier uninstall has
  // saved "off".
  if NewInstall then
    if not RunDaemonProgram('service install') then
      SuppressibleMsgBox('CloudFerry could not be set to start when you sign in. You can switch that on in its settings.', mbError, MB_OK, IDOK);
end;

// What Setup closed or stopped comes back, also after a failure. With /UPDATE=1
// the app asked for the update and is back in any case, with the window that
// says how it went.
procedure DeinitializeSetup();
var
  Code: Integer;
  Params: String;
begin
  ReleaseInstalling();
  if not Announced then
    exit;
  if ExpandConstant('{param:UPDATE|0}') = '1' then begin
    if Replaced then
      Params := '--view=updated'
    else
      Params := '--view=update';
  end else if (AppRan or DaemonRan) and (WizardSilent or not Replaced) then
    Params := '--background'
  else
    exit;
  if FileExists(InstallDir() + '\cloudferry-app.exe') then
    Exec(InstallDir() + '\cloudferry-app.exe', Params, InstallDir(), SW_SHOWNORMAL, ewNoWait, Code);
end;

// Uninstall: a step that fails leaves no entry that points to nothing.
procedure RemoveMenu(ClassName: String);
var
  Key: String;
begin
  Key := 'Software\Classes\' + ClassName + '\shell\CloudFerry';
  if RegValueExists(HKCU, Key, 'CloudFerryOwner') then
    RegDeleteKeyIncludingSubkeys(HKCU, Key);
end;

procedure RemoveLeftEntries();
var
  Command: String;
begin
  if RegQueryStringValue(HKCU, RunKey, 'CloudFerry', Command) then
    if CompareText(Command, '"' + ExpandConstant('{app}') + '\cloudferry-app.exe" --background') = 0 then begin
      RegDeleteValue(HKCU, RunKey, 'CloudFerry');
      RegDeleteValue(HKCU, ApprovedKey, 'CloudFerry');
    end;
  RemoveMenu('*');
  RemoveMenu('Directory');
  RemoveMenu('Directory\Background');
end;

// A program that has just ended can hold its file for a moment.
procedure DeletePrograms();
var
  I, Try_: Integer;
  Names: TArrayOfString;
  Path: String;
begin
  Names := ProgramFiles();
  for I := 0 to GetArrayLength(Names) - 1 do begin
    Path := ExpandConstant('{app}\') + Names[I];
    for Try_ := 1 to 50 do begin
      if not FileExists(Path) then
        break;
      if DeleteFile(Path) then
        break;
      Sleep(200);
    end;
    if FileExists(Path) then
      Log('cannot delete ' + Path);
  end;
end;

procedure Refuse(Reason: String);
begin
  SuppressibleMsgBox(Reason, mbError, MB_OK, IDOK);
  Log(Reason);
  Abort;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Ran: Boolean;
  Code: Integer;
begin
  // After "Are you sure?" and before anything is removed.
  if CurUninstallStep <> usAppMutexCheck then
    exit;
  HoldInstalling();
  Ran := CheckForMutexes(AppMutex);
  if not CloseApp() then
    Refuse('CloudFerry is still open, so nothing was removed. Quit it from its icon in the taskbar, then uninstall it again.');
  if not StopDaemon() then begin
    // The app that was closed comes back. It does not start while this is held.
    ReleaseInstalling();
    if Ran then
      Exec(ExpandConstant('{app}\cloudferry-app.exe'), '--background', ExpandConstant('{app}'), SW_SHOWNORMAL, ewNoWait, Code);
    Refuse('CloudFerry''s background program did not stop, so nothing was removed. Sign out of Windows and in again, then uninstall it again.');
  end;
  if FileExists(ExpandConstant('{app}\cloudferry.exe')) then begin
    RunDaemonProgram('integration uninstall');
    RunDaemonProgram('service uninstall');
  end;
  RemoveLeftEntries();
  DeletePrograms();
end;
