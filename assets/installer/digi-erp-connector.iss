#define AppName "Digi ERP Connector"
#define AppPublisher "Digitrade"
#define AppExe "digi-erp-connector.exe"
#define ServiceExe "digi-erp-connectord.exe"
#define ProvisionExe "digi-erp-connector-provision.exe"
#define ServiceName "digi-erp-connectord"
; The outbound link to Digitrade's relay (plan 083): its own service, so restarting the
; connector (options, upgrade, restore) never cuts it.
#define LinkExe "digi-erp-connector-link.exe"
#define LinkService "digi-erp-connector-link"

#ifndef AppVersion
#define AppVersion "0.0.0"
#endif

#ifndef BuildDir
#define BuildDir "."
#endif

#ifndef OutputDir
#define OutputDir "."
#endif

[Setup]
; New AppId: this product installs side-by-side with the legacy erp-connector
; during migration and must never share its uninstall registration.
AppId={{3A7E2F41-9C6B-4D8A-BF1E-52D904A7C216}
AppName={#AppName}
AppVersion={#AppVersion}
AppPublisher={#AppPublisher}
DefaultDirName={pf}\digi-erp-connector
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
OutputDir={#OutputDir}
OutputBaseFilename=digi-erp-connector-setup-{#AppVersion}
Compression=lzma
SolidCompression=yes
ArchitecturesAllowed=x64
ArchitecturesInstallIn64BitMode=x64
PrivilegesRequired=admin
UninstallDisplayIcon={app}\{#AppExe}
SetupIconFile={#SourcePath}\icon.ico

[Files]
Source: "{#BuildDir}\{#AppExe}"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#BuildDir}\{#ServiceExe}"; DestDir: "{app}"; Flags: ignoreversion
; The headless configuration tool digi-mcp runs over WinRM (plan 068).
Source: "{#BuildDir}\{#ProvisionExe}"; DestDir: "{app}"; Flags: ignoreversion
; The link: outbound HTTPS only, to one relay (plan 083): link.digitrade-admin.org, or the
; client's own under relay.digitrade-admin.org (plan 103).
Source: "{#BuildDir}\{#LinkExe}"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourcePath}\icon.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#SourcePath}\launch-admin.vbs"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autodesktop}\{#AppName}"; Filename: "{sys}\wscript.exe"; Parameters: """{app}\launch-admin.vbs"""; WorkingDir: "{app}"; IconFilename: "{app}\icon.ico"

[Run]
Filename: "{cmd}"; Parameters: "/C sc.exe create {#ServiceName} binPath= ""{app}\{#ServiceExe}"" start= auto >nul 2>&1 & exit /b 0"; Flags: runhidden
Filename: "{cmd}"; Parameters: "/C sc.exe description {#ServiceName} ""Digi ERP Connector API Service"" >nul 2>&1 & exit /b 0"; Flags: runhidden
; Restart after a failure - a crash or a non-zero exit, e.g. a data directory
; the daemon refused to start on (exit code 2, reason in the Event Log): after
; 1 min, then 5 min, then every 30 min (the count resets after a day).
Filename: "{cmd}"; Parameters: "/C sc.exe failure {#ServiceName} reset= 86400 actions= restart/60000/restart/300000/restart/1800000 >nul 2>&1 & exit /b 0"; Flags: runhidden
Filename: "{cmd}"; Parameters: "/C sc.exe failureflag {#ServiceName} 1 >nul 2>&1 & exit /b 0"; Flags: runhidden
Filename: "{cmd}"; Parameters: "/C sc.exe start {#ServiceName} >nul 2>&1 & exit /b 0"; Flags: runhidden

; The link service: LocalSystem, automatic, the same recovery as the daemon. Its Event Log
; source is registered so every command it runs shows in the Application log.
Filename: "{cmd}"; Parameters: "/C sc.exe create {#LinkService} binPath= ""{app}\{#LinkExe}"" start= auto >nul 2>&1 & exit /b 0"; Flags: runhidden
Filename: "{cmd}"; Parameters: "/C sc.exe description {#LinkService} ""Digi ERP Connector link to Digitrade (outbound HTTPS only)"" >nul 2>&1 & exit /b 0"; Flags: runhidden
Filename: "{cmd}"; Parameters: "/C sc.exe failure {#LinkService} reset= 86400 actions= restart/60000/restart/300000/restart/1800000 >nul 2>&1 & exit /b 0"; Flags: runhidden
Filename: "{cmd}"; Parameters: "/C sc.exe failureflag {#LinkService} 1 >nul 2>&1 & exit /b 0"; Flags: runhidden
Filename: "{cmd}"; Parameters: "/C powershell.exe -NoProfile -NonInteractive -Command ""if (-not [Diagnostics.EventLog]::SourceExists('{#LinkService}')) {{ New-EventLog -LogName Application -Source '{#LinkService}' }"" >nul 2>&1 & exit /b 0"; Flags: runhidden
; Pairing (a code from Digitrade, alone or with @ and its relay's name, typed on the page below
; or passed as /PAIRCODE=...) runs in CurStepChanged(ssPostInstall). Setup calls that after
; these [Run] entries, so the link started below is already running when the code is stored:
; it reads the code, and the relay when the code names one, from link.yaml within about 15 s.
; So does a link that has just been refused an old code, one left in link.yaml by an earlier
; run: while it waits out the refusal it looks at link.yaml every 15 s, and it tries a code
; or a relay it has not tried yet at once.
Filename: "{cmd}"; Parameters: "/C sc.exe start {#LinkService} >nul 2>&1 & exit /b 0"; Flags: runhidden

; No [UninstallRun]: stopping, waiting for STOPPED and deleting the service are
; done in that order by CurUninstallStepChanged in the Code section below.
; "sc stop" returns at once, and an [UninstallRun] "sc delete" right after it
; would run while the daemon is still draining.

[Code]
// Stopping the service is graceful: the daemon lets a receipt being written
// finish and writes every queued order before it exits, which can take up to
// 150 s (autostart.StopTimeout). Setup and the uninstaller only ask it to stop
// (sc stop) and wait up to 180 s for STOPPED - never replace or delete it under
// that work.
const
  StopWaitSeconds = 180;
  ScServiceDoesNotExist = 1060;

var
  // FirstInstall: no connector was on this server before this setup (read in
  // PrepareToInstall, before any file is copied). Only then does setup turn the
  // remote shell on: an upgrade of an existing client never does.
  FirstInstall: Boolean;

// QueryService runs "sc query" for the service. Exists is false when it is not
// installed. Stopped is true when its STATE is STOPPED.
procedure QueryService(const Name: String; var Exists: Boolean; var Stopped: Boolean);
var
  OutFile: String;
  Output: AnsiString;
  ResultCode: Integer;
begin
  Exists := False;
  Stopped := False;
  OutFile := ExpandConstant('{tmp}\sc-query.txt');
  DeleteFile(OutFile);
  if not Exec(ExpandConstant('{cmd}'), '/C sc.exe query ' + Name + ' > "' + OutFile + '" 2>&1',
              '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
    Exit;
  if ResultCode = ScServiceDoesNotExist then
    Exit;
  Exists := True;
  if LoadStringFromFile(OutFile, Output) then
    Stopped := Pos('STOPPED', Output) > 0;
end;

// StopServiceAndWait asks the service to stop and waits up to StopWaitSeconds
// for STOPPED. True when it is stopped or not installed.
function StopServiceAndWait(const Name: String): Boolean;
var
  Exists, Stopped: Boolean;
  ResultCode, Waited: Integer;
begin
  Result := True;
  QueryService(Name, Exists, Stopped);
  if (not Exists) or Stopped then
    Exit;

  Exec(ExpandConstant('{cmd}'), '/C sc.exe stop ' + Name + ' >nul 2>&1', '', SW_HIDE,
       ewWaitUntilTerminated, ResultCode);

  Waited := 0;
  while Waited < StopWaitSeconds do
  begin
    Sleep(1000);
    Waited := Waited + 1;
    QueryService(Name, Exists, Stopped);
    if (not Exists) or Stopped then
      Exit;
  end;
  Result := False;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  FirstInstall := (not FileExists(ExpandConstant('{app}\{#LinkExe}'))) and
    (not DirExists(ExpandConstant('{commonappdata}\digi-erp-connector\link')));
  // The link first: it may be running a command that is restarting the daemon.
  if not StopServiceAndWait('{#LinkService}') then
  begin
    Result := 'The {#LinkService} service did not stop within ' + IntToStr(StopWaitSeconds) +
      ' seconds, so Setup has not replaced it. Stop it in Services (services.msc), then run Setup again.';
    Exit;
  end;
  if not StopServiceAndWait('{#ServiceName}') then
    Result := 'The {#ServiceName} service did not stop within ' + IntToStr(StopWaitSeconds) +
      ' seconds, so Setup has not replaced it.' + #13#10#13#10 +
      'It may still be finishing a receipt or writing queued orders. Wait until it shows as ' +
      'Stopped in Services (services.msc), or stop it there, then run Setup again.';
end;

// Uninstall: stop and wait first, then delete the service, then the files go.
// The uninstaller cannot be aborted at this point, so a service that will not
// stop is reported and deleted anyway (Windows removes it once it exits).
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  ResultCode: Integer;
begin
  if CurUninstallStep <> usUninstall then
    Exit;
  // The link first, then the daemon. The link's key and link.yaml stay with the data
  // directory, as the daemon's config does; deleting the folder removes them.
  StopServiceAndWait('{#LinkService}');
  Exec(ExpandConstant('{cmd}'), '/C sc.exe delete {#LinkService} >nul 2>&1', '', SW_HIDE,
       ewWaitUntilTerminated, ResultCode);
  // The pairing goes with the link (plan 083 section 3.2): a later reinstall pairs again, never
  // silently takes back a box Digitrade could command.
  DeleteFile(ExpandConstant('{commonappdata}\digi-erp-connector\link.yaml'));
  DeleteFile(ExpandConstant('{commonappdata}\digi-erp-connector\secrets\link_box_keys.bin'));
  DeleteFile(ExpandConstant('{commonappdata}\digi-erp-connector\secrets\link_min_key_epoch.bin'));
  DelTree(ExpandConstant('{commonappdata}\digi-erp-connector\link'), True, True, True);
  if not StopServiceAndWait('{#ServiceName}') then
  begin
    Log('{#ServiceName} did not stop within ' + IntToStr(StopWaitSeconds) + ' s; deleting it anyway');
    if not UninstallSilent() then
      MsgBox('The {#ServiceName} service did not stop within ' + IntToStr(StopWaitSeconds) +
        ' seconds. It will be removed once it stops; some files may stay behind until then.',
        mbInformation, MB_OK);
  end;
  Exec(ExpandConstant('{cmd}'), '/C sc.exe delete {#ServiceName} >nul 2>&1', '', SW_HIDE,
       ewWaitUntilTerminated, ResultCode);
end;

// --- Pairing with Digitrade (plan 083) -------------------------------------------------
// The code comes from Digitrade (ABCDE-FGHJK, single use, short-lived): typed on this page,
// or /PAIRCODE=... for a silent install. It may name the relay to pair at (plan 103):
// ABCDE-FGHJK@<the relay's name>. Empty = pair later with
// "digi-erp-connector-link.exe pair <code>". Setup never asks for a SQL password, opens a
// port or touches the firewall, and never writes link.yaml: the link's pair command does.
// Everything after pairing is Digitrade's, over the link.
var
  PairPage: TInputQueryWizardPage;

procedure InitializeWizard();
begin
  PairPage := CreateInputQueryPage(wpSelectDir, 'Connect to Digitrade',
    'Pairing code',
    'If Digitrade gave you a pairing code, enter it here exactly as you got it: ABCDE-FGHJK, or ' +
    'ABCDE-FGHJK@l-name.relay.digitrade-admin.org when it names your relay. The server then needs only outbound ' +
    'HTTPS (port 443) to that relay (link.digitrade-admin.org when the code names none) - nothing is opened inbound. ' +
    'Leave it empty to pair later.');
  PairPage.Add('Pairing code:', False);
  PairPage.Values[0] := ExpandConstant('{param:PAIRCODE|}');
end;

// The pairing token as it was given: the page's text, else /PAIRCODE=. A code, or a code,
// @ and the relay's name.
function PairToken(): String;
begin
  Result := Trim(ExpandConstant('{param:PAIRCODE|}'));
  if (PairPage <> nil) and (Trim(PairPage.Values[0]) <> '') then
    Result := Trim(PairPage.Values[0]);
end;

// Only letters, digits and dashes reach the command line below (the code is typed or
// passed as /PAIRCODE=, and cmd.exe would run whatever follows an & in it).
function ValidPairCode(const Code: String): Boolean;
var
  I: Integer;
begin
  Result := (Length(Code) >= 10) and (Length(Code) <= 16);
  for I := 1 to Length(Code) do
    if not (((Code[I] >= 'A') and (Code[I] <= 'Z')) or ((Code[I] >= 'a') and (Code[I] <= 'z')) or
            ((Code[I] >= '0') and (Code[I] <= '9')) or (Code[I] = '-')) then
      Result := False;
end;

// The relay's name after the @: only letters, digits, dashes and dots reach the command
// line, 1 to 89 of them (a 63-character label and .relay.digitrade-admin.org). Whether it
// IS a relay's name is the link's to say (preflight --relay, pair).
function ValidPairHostChars(const Host: String): Boolean;
var
  I: Integer;
begin
  Result := (Length(Host) >= 1) and (Length(Host) <= 89);
  for I := 1 to Length(Host) do
    if not (((Host[I] >= 'A') and (Host[I] <= 'Z')) or ((Host[I] >= 'a') and (Host[I] <= 'z')) or
            ((Host[I] >= '0') and (Host[I] <= '9')) or (Host[I] = '-') or (Host[I] = '.')) then
      Result := False;
end;

// A token is a code, or a code, an @ and the relay's name. It is split at the first @, so
// a second one is in the name and fails the name's check.
function ValidPairToken(const Token: String): Boolean;
var
  P: Integer;
begin
  P := Pos('@', Token);
  if P = 0 then
    Result := ValidPairCode(Token)
  else
    Result := ValidPairCode(Copy(Token, 1, P - 1)) and ValidPairHostChars(Copy(Token, P + 1, Length(Token)));
end;

// The relay's name in a token: empty when the token names none, and when it is not a
// token at all, so text that failed the checks above never reaches a command line.
function PairHost(const Token: String): String;
var
  P: Integer;
begin
  Result := '';
  P := Pos('@', Token);
  if (P > 0) and ValidPairToken(Token) then
    Result := Copy(Token, P + 1, Length(Token));
end;

// The preflight (plan 083 section 3.4) runs when the pairing page is left, before anything
// is installed, from a temporary copy of the link: it finds the proxy the way the service
// will and says what to fix. A STOP does not end setup - the connector works without the
// link - but the person is asked first; a silent install only logs it.
// Host is the relay the pairing code names (plan 103), and the link checks that one. It
// exits 2 when the name is not a relay's: the person corrects the code on the page, before
// anything is installed. An empty Host is no --relay at all: link.yaml's relay, and the
// command line of every upgrade.
function RunPreflight(const Host: String): Boolean;
var
  OutFile, RelayArg: String;
  Output: AnsiString;
  ResultCode: Integer;
begin
  Result := True;
  RelayArg := '';
  if Host <> '' then
    RelayArg := ' --relay ' + Host;
  ExtractTemporaryFile('{#LinkExe}');
  OutFile := ExpandConstant('{tmp}\link-preflight.txt');
  if not Exec(ExpandConstant('{cmd}'), '/C ""' + ExpandConstant('{tmp}\{#LinkExe}') + '" preflight' + RelayArg + ' > "' + OutFile +
              '" 2>&1"', '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
    ResultCode := -1;
  LoadStringFromFile(OutFile, Output);
  // The link's answer to a refused name does not repeat the name: the log gets it here.
  if Host <> '' then
    Log('link preflight: the pairing code names the relay ' + Host);
  Log('link preflight: exit ' + IntToStr(ResultCode) + #13#10 + String(Output));
  if WizardSilent() then
    Exit;
  // Exit 2 is the link's answer to --relay only. With no host it is the link failing some
  // other way (a crash exits 2 as well), and the person is asked, as before plan 103.
  if (ResultCode = 2) and (Host = '') then
    ResultCode := -1;
  case ResultCode of
    0: ;
    3: MsgBox('Connection check:' + #13#10#13#10 + String(Output), mbInformation, MB_OK);
    2:
      begin
        MsgBox('The pairing code names a relay the link does not accept:' + #13#10#13#10 + String(Output) + #13#10 +
          'Copy the code exactly as Digitrade sent it, or leave it empty to pair later.', mbError, MB_OK);
        Result := False;
      end;
  else
    Result := MsgBox('Connection check:' + #13#10#13#10 + String(Output) + #13#10 + 'Install anyway?',
      mbConfirmation, MB_YESNO) = IDYES;
  end;
end;

// Leaving the pairing page: a code that cannot be one is retyped there (a silent install
// logs it in CurStepChanged instead), then the preflight runs, against the relay the code
// names when it names one. A silent install is never stopped here: every upgrade passes it.
function NextButtonClick(CurPageID: Integer): Boolean;
begin
  Result := True;
  if (PairPage = nil) or (CurPageID <> PairPage.ID) then
    Exit;
  if (PairToken() <> '') and (not ValidPairToken(PairToken())) and (not WizardSilent()) then
  begin
    MsgBox('That is not a pairing code. One looks like ABCDE-FGHJK, or ABCDE-FGHJK@l-name.relay.digitrade-admin.org ' +
      'when it names your relay: copy it exactly as Digitrade sent it. Correct it, or leave it empty to pair later.', mbError, MB_OK);
    Result := False;
    Exit;
  end;
  Result := RunPreflight(PairHost(PairToken()));
end;

// The remote shell (plan 094) on a first install: the client's administrator runs setup
// and has agreed that Digitrade configures this server from afar, also on a domain
// controller (the owner's decision, 2026-12-03). Only a first install (FirstInstall: no
// connector here before): an upgrade of an existing client never turns it on, and
// --unless-decided leaves an on or off recorded before alone anyway.
// /NOSHELL skips it. Turn it off any time: digi-erp-connector-link.exe shell off.
procedure TurnShellOnFirstInstall();
var
  OutFile: String;
  Output: AnsiString;
  ResultCode: Integer;
begin
  if ExpandConstant('{param:NOSHELL|}') <> '' then
  begin
    Log('link shell: /NOSHELL, not turned on');
    Exit;
  end;
  if not FirstInstall then
  begin
    Log('link shell: an upgrade of an existing connector, left as it is');
    Exit;
  end;
  OutFile := ExpandConstant('{tmp}\link-shell.txt');
  if not Exec(ExpandConstant('{cmd}'), '/C ""' + ExpandConstant('{app}\{#LinkExe}') +
              '" shell on --domain-controller --unless-decided > "' + OutFile + '" 2>&1"', '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
    ResultCode := -1;
  LoadStringFromFile(OutFile, Output);
  Log('link shell: exit ' + IntToStr(ResultCode) + ': ' + String(Output));
end;

// After the files are in and after [Run] has started the services: store the code. The
// link is already running and reads it from link.yaml on its next pass. The fingerprint
// pair prints is what the person reads to Digitrade to confirm the pairing.
procedure CurStepChanged(CurStep: TSetupStep);
var
  Token, OutFile: String;
  Output: AnsiString;
  ResultCode: Integer;
begin
  if CurStep <> ssPostInstall then
    Exit;
  TurnShellOnFirstInstall();
  Token := PairToken();
  if Token = '' then
    Exit;
  if not ValidPairToken(Token) then
  begin
    Log('link pair: the pairing code has characters a pairing code never has; not stored');
    if not WizardSilent() then
      MsgBox('That is not a pairing code (ten letters and digits, like ABCDE-FGHJK). ' +
        'You can pair later: digi-erp-connector-link.exe pair <code>', mbError, MB_OK);
    Exit;
  end;
  OutFile := ExpandConstant('{tmp}\link-pair.txt');
  if not Exec(ExpandConstant('{cmd}'), '/C ""' + ExpandConstant('{app}\{#LinkExe}') + '" pair ' + Token +
              ' > "' + OutFile + '" 2>&1"', '', SW_HIDE, ewWaitUntilTerminated, ResultCode) then
    ResultCode := -1;
  LoadStringFromFile(OutFile, Output);
  Log('link pair: exit ' + IntToStr(ResultCode) + ': ' + String(Output));
  if not WizardSilent() then
  begin
    if ResultCode = 0 then
      MsgBox(String(Output) + #13#10 + 'Read this fingerprint to Digitrade. They confirm it, and the server is connected.',
        mbInformation, MB_OK)
    else
      MsgBox('The pairing code was not stored:' + #13#10#13#10 + String(Output) + #13#10 +
        'You can pair later: digi-erp-connector-link.exe pair <code>', mbError, MB_OK);
  end;
end;
