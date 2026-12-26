Unicode True
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "x64.nsh"

Name "MeDrop"
OutFile "${OUT_FILE}"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\MeDrop"
InstallDirRegKey HKCU "Software\MeDrop" "InstallDir"

!define UNINSTALL_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\MeDrop"
!define WEBVIEW2_CLIENT "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"
!define WEBVIEW2_URL "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

!define MUI_ICON "${ICON_FILE}"
!define MUI_UNICON "${ICON_FILE}"

!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "MeDrop"
VIAddVersionKey "FileDescription" "MeDrop installer"
VIAddVersionKey "CompanyName" "MeDrop contributors"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"

Function EnsureWebView2
  SetRegView 32
  ReadRegStr $0 HKLM "SOFTWARE\Microsoft\EdgeUpdate\Clients\${WEBVIEW2_CLIENT}" "pv"
  ${If} $0 != ""
  ${AndIf} $0 != "0.0.0.0"
    SetRegView 64
    Return
  ${EndIf}
  SetRegView 64
  ReadRegStr $0 HKCU "Software\Microsoft\EdgeUpdate\Clients\${WEBVIEW2_CLIENT}" "pv"
  ${If} $0 != ""
  ${AndIf} $0 != "0.0.0.0"
    Return
  ${EndIf}

  DetailPrint "Installing Microsoft WebView2 Runtime..."
  InitPluginsDir
  StrCpy $1 "$PLUGINSDIR\MicrosoftEdgeWebview2Setup.exe"
  nsExec::ExecToStack 'powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command "$$ErrorActionPreference=''Stop''; [Net.ServicePointManager]::SecurityProtocol=[Net.SecurityProtocolType]::Tls12; Invoke-WebRequest -UseBasicParsing -Uri ''${WEBVIEW2_URL}'' -OutFile ''$1''; $$sig=Get-AuthenticodeSignature -LiteralPath ''$1''; if ($$sig.Status -ne ''Valid'' -or $$sig.SignerCertificate.Subject -notlike ''*Microsoft Corporation*'') { throw ''invalid WebView2 bootstrapper signature'' }"'
  Pop $2
  Pop $3
  ${If} $2 != 0
    MessageBox MB_OK|MB_ICONEXCLAMATION "Could not download Microsoft WebView2 Runtime. Install it from Microsoft and try again." /SD IDOK
    Abort
  ${EndIf}
  ExecWait '"$1" /silent /install' $2
  Delete "$1"
  ${If} $2 != 0
    MessageBox MB_OK|MB_ICONEXCLAMATION "WebView2 Runtime installation did not complete (code $2)." /SD IDOK
    Abort
  ${EndIf}
FunctionEnd

Section "MeDrop" SecMain
  Call EnsureWebView2
  SetOutPath "$INSTDIR"
  File "${STAGE_DIR}\MeDrop.exe"
  File "${STAGE_DIR}\LICENSE"
  File "${STAGE_DIR}\SECURITY.md"
  File "${STAGE_DIR}\DESKTOP-README.md"

  SetOutPath "$INSTDIR\bin"
  File "${STAGE_DIR}\bin\share.exe"
  File "${STAGE_DIR}\bin\shared.exe"
  File "${STAGE_DIR}\bin\share-lan.exe"
  File "${STAGE_DIR}\bin\share-pair.exe"

  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortcut "$SMPROGRAMS\MeDrop.lnk" "$INSTDIR\MeDrop.exe" "" "$INSTDIR\MeDrop.exe" 0

  WriteRegStr HKCU "Software\MeDrop" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayName" "MeDrop"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "Publisher" "MeDrop contributors"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "DisplayIcon" "$INSTDIR\MeDrop.exe,0"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTALL_KEY}" "NoRepair" 1
SectionEnd

Section "Uninstall"
  Delete "$SMPROGRAMS\MeDrop.lnk"
  Delete "$INSTDIR\bin\share.exe"
  Delete "$INSTDIR\bin\shared.exe"
  Delete "$INSTDIR\bin\share-lan.exe"
  Delete "$INSTDIR\bin\share-pair.exe"
  RMDir "$INSTDIR\bin"
  Delete "$INSTDIR\MeDrop.exe"
  Delete "$INSTDIR\LICENSE"
  Delete "$INSTDIR\SECURITY.md"
  Delete "$INSTDIR\DESKTOP-README.md"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNINSTALL_KEY}"
  DeleteRegKey HKCU "Software\MeDrop"
SectionEnd
