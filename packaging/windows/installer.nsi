; Windows installer. build.sh passes VERSION, PROGRAM, RESCUE, WEBVIEW and OUT.
Unicode true
SetCompressor /SOLID lzma
ManifestDPIAware true
RequestExecutionLevel admin

!include MUI2.nsh
!include LogicLib.nsh
!include x64.nsh
!include WinVer.nsh
!include FileFunc.nsh

!define NAME "Netmost"
; Its name before. The folders keep it: services, rules of the firewall and pinned
; shortcuts of the user point there.
!define FOLDER "Network_Mesh"
!define EXE "network-mesh.exe"
; Opens the internet when the program itself is broken, see internal/rescue.
!define RESCUE_EXE "restore-internet.exe"
; The program used to be called Tailscale Many. The key stays, so that this
; installer updates the old program instead of adding a second one.
!define OLD_NAME "Tailscale Many"
!define OLD_EXE "tailscale-many.exe"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\TailscaleMany"
; The networks of the program, see internal/vpn/wireguard_windows.go and
; openvpn_windows.go.
!define NETS "$PROGRAMFILES64\Network_Mesh\WireGuard"
!define OVPN "$PROGRAMFILES64\Network_Mesh\OpenVPN"
!define EDGE "Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

Name "${NAME}"
OutFile "${OUT}"
InstallDir "$PROGRAMFILES64\${FOLDER}"
BrandingText "${NAME} ${VERSION}"
VIProductVersion "${VERSION}.0"
VIAddVersionKey /LANG=0 "ProductName" "${NAME}"
VIAddVersionKey /LANG=0 "FileDescription" "${NAME} Setup"
VIAddVersionKey /LANG=0 "FileVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "ProductVersion" "${VERSION}"
VIAddVersionKey /LANG=0 "LegalCopyright" "Недбайло Костянтин Геннадійович, GNU GPL v3"
VIAddVersionKey /LANG=0 "CompanyName" "Недбайло Костянтин Геннадійович"

!define MUI_ICON "..\..\build\windows\icon.ico"
!define MUI_UNICON "..\..\build\windows\icon.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_FUNCTION Launch
!define MUI_LANGDLL_ALLLANGUAGES
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "Ukrainian"

LangString Maker ${LANG_ENGLISH} "Kostiantyn Nedbailo"
LangString Maker ${LANG_UKRAINIAN} "Недбайло Костянтин Геннадійович"
LangString Program ${LANG_ENGLISH} "Program"
LangString Program ${LANG_UKRAINIAN} "Програма"
LangString Desktop ${LANG_ENGLISH} "Desktop shortcut"
LangString Desktop ${LANG_UKRAINIAN} "Ярлик на робочому столі"
LangString Rescue ${LANG_ENGLISH} "Restore the internet (${NAME})"
LangString Rescue ${LANG_UKRAINIAN} "Повернути інтернет (${NAME})"
LangString StillClosed ${LANG_ENGLISH} "${NAME} is removed, but its protection could not be turned off, so the internet may stay closed.$\r$\n$\r$\nRestart the computer and open “Restore the internet (${NAME})” in the Start menu."
LangString StillClosed ${LANG_UKRAINIAN} "${NAME} видалено, але його захист вимкнути не вдалося, тож інтернет може лишитися закритим.$\r$\n$\r$\nПерезавантажте комп'ютер і відкрийте «Повернути інтернет (${NAME})» у меню «Пуск»."
LangString DropNets ${LANG_ENGLISH} "Delete the WireGuard and OpenVPN networks added in ${NAME}, with their keys, too?$\r$\n$\r$\nIf you choose No, they are back after ${NAME} is installed again."
LangString DropNets ${LANG_UKRAINIAN} "Видалити також мережі WireGuard і OpenVPN, додані в ${NAME}, разом із ключами?$\r$\n$\r$\nЯкщо вибрати «Ні», вони повернуться, коли ви знову встановите ${NAME}."
LangString OldWindows ${LANG_ENGLISH} "${NAME} needs 64-bit Windows 10 or later."
LangString OldWindows ${LANG_UKRAINIAN} "${NAME} потребує 64-розрядної Windows 10 або новішої."
LangString WebView ${LANG_ENGLISH} "Installing Microsoft WebView2, which shows the window..."
LangString WebView ${LANG_UKRAINIAN} "Встановлення Microsoft WebView2, потрібного для вікна..."

Var OldDir

Function .onInit
  ${IfNot} ${RunningX64}
  ${OrIfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "$(OldWindows)" /SD IDOK
    SetErrorLevel 64
    Quit
  ${EndIf}
  SetRegView 64
  SetShellVarContext all
  ; An update goes where the program already is, except from the folder with
  ; the old name.
  ReadRegStr $OldDir HKLM "${UNINST_KEY}" "InstallLocation"
  ${If} $OldDir != ""
  ${AndIf} $OldDir != "$PROGRAMFILES64\${OLD_NAME}"
  ${AndIf} $INSTDIR == "$PROGRAMFILES64\${FOLDER}"
    StrCpy $INSTDIR $OldDir
  ${EndIf}
FunctionEnd

Function un.onInit
  SetRegView 64
  SetShellVarContext all
FunctionEnd

; The installer runs as administrator. Explorer starts the program with the
; ordinary rights of the user.
Function Launch
  Exec '"$WINDIR\explorer.exe" "$INSTDIR\${EXE}"'
FunctionEnd

!macro StopProgram
  ; Networks run in this program. An old version does not know this
  ; order and would wait for somebody to close a message, but has none of them.
  ${If} ${FileExists} "${NETS}\*.conf*"
  ${OrIf} ${FileExists} "${OVPN}\list\*.json"
    nsExec::ExecToLog /TIMEOUT=120000 '"$INSTDIR\${EXE}" helper vpn pause'
    Pop $0
  ${EndIf}
  nsExec::ExecToLog '"$SYSDIR\net.exe" stop NetworkMeshDriver'
  Pop $0
  nsExec::ExecToLog '"$SYSDIR\net.exe" stop TailscaleMany'
  Pop $0
  nsExec::ExecToLog '"$SYSDIR\net.exe" stop NetworkMeshNet'
  Pop $0
  nsExec::ExecToLog '"$SYSDIR\net.exe" stop NetworkMeshQuiet'
  Pop $0
  ; What it has closed stays closed.
  nsExec::ExecToLog '"$SYSDIR\net.exe" stop NetworkMeshLock'
  Pop $0
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /F /IM ${EXE}'
  Pop $0
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /F /IM ${OLD_EXE}'
  Pop $0
  nsExec::ExecToLog '"$SYSDIR\taskkill.exe" /F /IM ${RESCUE_EXE}'
  Pop $0
  Sleep 500
!macroend

; Its name depends on the language of the installer.
!macro DropRescue
  Delete "$SMPROGRAMS\Restore the internet (${NAME}).lnk"
  Delete "$SMPROGRAMS\Повернути інтернет (${NAME}).lnk"
!macroend

Section "$(Program)"
  SectionIn RO
  !insertmacro StopProgram
  SetOutPath $INSTDIR
  File "/oname=${EXE}" "${PROGRAM}"
  ${If} $OldDir != ""
    Delete "$OldDir\${OLD_EXE}"
    ${If} $OldDir != $INSTDIR
      Delete "$OldDir\${EXE}"
      Delete "$OldDir\uninstall.exe"
      Delete "$OldDir\${RESCUE_EXE}"
      RMDir "$OldDir" ; only if nothing else is there
    ${EndIf}
  ${EndIf}
  Delete "$SMPROGRAMS\${OLD_NAME}.lnk"
  Delete "$DESKTOP\${OLD_NAME}.lnk"
  Delete "$SMPROGRAMS\${FOLDER}.lnk"
  Delete "$DESKTOP\${FOLDER}.lnk"
  CreateShortcut "$SMPROGRAMS\${NAME}.lnk" "$INSTDIR\${EXE}"
  File "/oname=${RESCUE_EXE}" "${RESCUE}"
  !insertmacro DropRescue ; the language may be another one now
  CreateShortcut "$SMPROGRAMS\$(Rescue).lnk" "$INSTDIR\${RESCUE_EXE}"

  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayName" "${NAME}"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKLM "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${EXE}"
  WriteRegStr HKLM "${UNINST_KEY}" "Publisher" "$(Maker)"
  WriteRegStr HKLM "${UNINST_KEY}" "URLInfoAbout" "https://github.com/BlackKostia/Network_Mesh"
  WriteRegStr HKLM "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKLM "${UNINST_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKLM "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKLM "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKLM "${UNINST_KEY}" "EstimatedSize" $0

  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\${EDGE}" "pv"
  ${If} $0 == ""
    ReadRegStr $0 HKCU "Software\${EDGE}" "pv"
  ${EndIf}
  ${If} $0 == ""
    DetailPrint "$(WebView)"
    InitPluginsDir
    File "/oname=$PLUGINSDIR\webview2.exe" "${WEBVIEW}"
    ExecWait '"$PLUGINSDIR\webview2.exe" /silent /install'
  ${EndIf}

  ; Other devices reach the ports of bridges only if the firewall lets them in.
  ; The program itself opens nothing to them until the user makes a bridge. A
  ; service cannot ask, and a refused question leaves a rule that blocks. An
  ; update keeps what the user has changed since.
  nsExec::ExecToLog '"$SYSDIR\netsh.exe" advfirewall firewall show rule name="${FOLDER}"'
  Pop $0
  ${If} $0 != 0
    nsExec::ExecToLog '"$SYSDIR\netsh.exe" advfirewall firewall delete rule name=all program="$INSTDIR\${EXE}"'
    Pop $0
    nsExec::ExecToLog '"$SYSDIR\netsh.exe" advfirewall firewall add rule name="${FOLDER}" dir=in action=allow program="$INSTDIR\${EXE}"'
    Pop $0
  ${EndIf}

  ; Holds the network adapter for bridges, if there are such bridges.
  nsExec::ExecToLog '"$SYSDIR\net.exe" start NetworkMeshNet'
  Pop $0
  ; Keeps the internet closed without a VPN, if the user wants that.
  nsExec::ExecToLog '"$SYSDIR\net.exe" start NetworkMeshLock'
  Pop $0

  ; The networks that were on.
  nsExec::ExecToLog '"$INSTDIR\${EXE}" helper vpn resume'
  Pop $0

  ; Whoever has confirmed this installation is not asked again for each change.
  nsExec::ExecToLog '"$INSTDIR\${EXE}" helper quiet install'
  Pop $0

  ; Moves an existing service to this copy and starts it. Without a service it
  ; does nothing.
  nsExec::ExecToLog '"$INSTDIR\${EXE}" service update'
  Pop $0

  ; The program updates itself with /S /RELAUNCH from a folder of its own, in
  ; which this installer still runs. Windows clears it at its next start.
  RMDir /r "$INSTDIR\update"
  ${If} $EXEDIR == "$INSTDIR\update"
    Delete /REBOOTOK "$EXEPATH"
    RMDir /REBOOTOK "$INSTDIR\update"
  ${EndIf}
  ${GetParameters} $0
  ClearErrors
  ${GetOptions} $0 "/RELAUNCH" $1
  ${IfNot} ${Errors}
    Call Launch
  ${EndIf}
SectionEnd

Section "$(Desktop)"
  CreateShortcut "$DESKTOP\${NAME}.lnk" "$INSTDIR\${EXE}"
SectionEnd

; Networks and settings of the user stay, as the README says.
Section "Uninstall"
  ; A program that hangs must not hold up the rest.
  nsExec::ExecToLog /TIMEOUT=120000 '"$INSTDIR\${EXE}" helper quiet remove'
  Pop $0
  nsExec::ExecToLog /TIMEOUT=120000 '"$INSTDIR\${EXE}" service remove'
  Pop $0
  ; Nobody would open the internet again.
  nsExec::ExecToLog /TIMEOUT=120000 '"$INSTDIR\${EXE}" helper lock set'
  Pop $0
  StrCpy $R8 $0
  nsExec::ExecToLog /TIMEOUT=120000 '"$INSTDIR\${EXE}" helper vpn clear'
  Pop $0
  nsExec::ExecToLog /TIMEOUT=120000 '"$INSTDIR\${EXE}" helper net remove'
  Pop $0
  !insertmacro StopProgram
  ${If} $R8 != 0 ; once more, now that nothing of the program runs
    nsExec::ExecToLog /TIMEOUT=120000 '"$INSTDIR\${EXE}" helper lock set'
    Pop $0
    ${If} $0 != 0 ; the program is broken
      nsExec::ExecToLog '"$INSTDIR\${RESCUE_EXE}" /S'
      Pop $0
    ${EndIf}
    StrCpy $R8 $0
  ${EndIf}
  nsExec::ExecToLog '"$SYSDIR\netsh.exe" advfirewall firewall delete rule name=all program="$INSTDIR\${EXE}"'
  Pop $0
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "TailscaleMany"
  ; Browsers must not look for the proxy of a program that is gone.
  !define INET "Software\Microsoft\Windows\CurrentVersion\Internet Settings"
  ReadRegStr $0 HKCU "${INET}" "AutoConfigURL"
  StrCpy $0 $0 17
  ${If} $0 == "http://127.0.0.1:"
    DeleteRegValue HKCU "${INET}" "AutoConfigURL"
  ${EndIf}
  Delete "$SMPROGRAMS\${NAME}.lnk"
  ; Shortcuts of programs with a network of their own belong to the user.
  SetShellVarContext current
  RMDir /r "$SMPROGRAMS\${FOLDER}"
  SetShellVarContext all
  Delete "$DESKTOP\${NAME}.lnk"
  Delete "$INSTDIR\${EXE}"
  ${If} $R8 == 0
    Delete "$INSTDIR\${RESCUE_EXE}"
    !insertmacro DropRescue
  ${EndIf}
  Delete "$INSTDIR\wintun.dll*"
  Delete "$INSTDIR\wireguard.dll*"
  Delete "$INSTDIR\uninstall.exe"
  RMDir /r "$INSTDIR\update"
  StrCpy $R7 0
  ${If} ${FileExists} "${NETS}\*.conf*"
  ${OrIf} ${FileExists} "${OVPN}\list\*.json"
    StrCpy $R7 1
  ${EndIf}
  ${If} $R7 == 1
  ${AndIf} ${Cmd} `MessageBox MB_YESNO|MB_DEFBUTTON2|MB_ICONQUESTION "$(DropNets)" /SD IDNO IDYES`
    RMDir /r "${NETS}"
    RMDir /r "${OVPN}"
  ${EndIf}
  RMDir "$INSTDIR" ; only if nothing else is there
  DeleteRegKey HKLM "${UNINST_KEY}"
  ${If} $R8 == 0
    DeleteRegKey HKLM "SOFTWARE\Network_Mesh"
  ${Else} ; the internet may still be closed, so the way out stays
    MessageBox MB_OK|MB_ICONEXCLAMATION "$(StillClosed)" /SD IDOK
  ${EndIf}
SectionEnd
