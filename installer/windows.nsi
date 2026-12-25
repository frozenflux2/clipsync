; ClipSync setup for Windows (NSIS 3). Built by build.sh:
;
;   makensis -DVERSION=1.1.0 -DEXE=…\ClipSync.exe -DICON=…\ClipSync.ico -DOUTFILE=…\Setup.exe windows.nsi
;
; Installs for the current user only, so it never asks for admin rights:
; into %LocalAppData%\Programs\ClipSync, like VS Code's user installer.
; The uninstaller removes everything ClipSync leaves behind.

Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "Sections.nsh"
!include "FileFunc.nsh"

!define APPID     "dev.clipsync.ClipSync"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\ClipSync"
!define RUNKEY    "Software\Microsoft\Windows\CurrentVersion\Run"
!define AUMIDKEY  "Software\Classes\AppUserModelId\${APPID}"
!define UNINSTEXE "Uninstall ClipSync.exe"

Name "ClipSync"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\Programs\ClipSync"
InstallDirRegKey HKCU "${UNINSTKEY}" "InstallLocation"
RequestExecutionLevel user
SetCompressor /SOLID lzma
ManifestDPIAware true
BrandingText "ClipSync ${VERSION}"

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "ClipSync"
VIAddVersionKey "FileDescription" "ClipSync Setup"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "LegalCopyright" ""

!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_ABORTWARNING

!define MUI_WELCOMEPAGE_TEXT "This will install ClipSync ${VERSION}.$\r$\n$\r$\nClipSync syncs copied text and images between your computers, for example between this PC and a remote machine you use through Jump Desktop or AnyDesk.$\r$\n$\r$\nNo administrator rights are needed. If ClipSync is already installed, it is updated and your settings are kept."
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!define MUI_FINISHPAGE_RUN "$INSTDIR\ClipSync.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Start ClipSync now"
!define MUI_FINISHPAGE_TEXT "ClipSync is installed. It runs in the system tray (click ^ next to the clock if you don't see it).$\r$\n$\r$\nTo remove it later: Settings > Apps, the Start menu (ClipSync > Uninstall ClipSync), or the tray menu."
!insertmacro MUI_PAGE_FINISH

!define MUI_UNCONFIRMPAGE_TEXT_TOP "ClipSync will be stopped and removed, together with everything it stored on this PC: its settings, secret, log, received files, start-at-login entry and shortcuts."
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_UNPAGE_FINISH

!insertmacro MUI_LANGUAGE "English"

; ClipSync keeps no unsaved state, so stopping it outright is safe.
!macro StopClipSync
	nsExec::Exec 'taskkill /F /IM ClipSync.exe'
	Pop $0
	Sleep 700
!macroend

Section "ClipSync (required)" SecApp
	SectionIn RO
	!insertmacro StopClipSync
	SetOutPath "$INSTDIR"
	File "/oname=ClipSync.exe" "${EXE}"
	File "/oname=ClipSync.ico" "${ICON}"
	WriteUninstaller "$INSTDIR\${UNINSTEXE}"

	CreateDirectory "$SMPROGRAMS\ClipSync"
	CreateShortcut "$SMPROGRAMS\ClipSync\ClipSync.lnk" "$INSTDIR\ClipSync.exe"
	CreateShortcut "$SMPROGRAMS\ClipSync\Uninstall ClipSync.lnk" "$INSTDIR\${UNINSTEXE}"

	; Lets Windows show ClipSync's name and icon on its notifications.
	WriteRegStr HKCU "${AUMIDKEY}" "DisplayName" "ClipSync"
	WriteRegStr HKCU "${AUMIDKEY}" "IconUri" "$INSTDIR\ClipSync.ico"

	; Settings > Apps entry.
	WriteRegStr HKCU "${UNINSTKEY}" "DisplayName" "ClipSync"
	WriteRegStr HKCU "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
	WriteRegStr HKCU "${UNINSTKEY}" "Publisher" "ClipSync"
	WriteRegStr HKCU "${UNINSTKEY}" "DisplayIcon" "$INSTDIR\ClipSync.exe"
	WriteRegStr HKCU "${UNINSTKEY}" "InstallLocation" "$INSTDIR"
	WriteRegStr HKCU "${UNINSTKEY}" "UninstallString" '"$INSTDIR\${UNINSTEXE}"'
	WriteRegStr HKCU "${UNINSTKEY}" "QuietUninstallString" '"$INSTDIR\${UNINSTEXE}" /S'
	WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1
	WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1
	${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
	WriteRegDWORD HKCU "${UNINSTKEY}" "EstimatedSize" "$0"
SectionEnd

Section "Start ClipSync when I log in" SecLogin
SectionEnd

Section /o "Desktop shortcut" SecDesktop
	CreateShortcut "$DESKTOP\ClipSync.lnk" "$INSTDIR\ClipSync.exe"
SectionEnd

; Applies the login choice either way: ticked adds it, unticked removes it.
Section "-login"
	${If} ${SectionIsSelected} ${SecLogin}
		WriteRegStr HKCU "${RUNKEY}" "ClipSync" '"$INSTDIR\ClipSync.exe"'
	${Else}
		DeleteRegValue HKCU "${RUNKEY}" "ClipSync"
	${EndIf}
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
	!insertmacro MUI_DESCRIPTION_TEXT ${SecApp} "The ClipSync app, Start menu shortcuts and an uninstaller."
	!insertmacro MUI_DESCRIPTION_TEXT ${SecLogin} "Start ClipSync in the system tray when you log in to Windows. You can change this later in ClipSync's settings."
	!insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "Put a ClipSync shortcut on the desktop."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Section "Uninstall"
	!insertmacro StopClipSync

	; The program. Files are removed by name and the folder only if it is then
	; empty, so a folder the user chose is never wiped.
	Delete "$INSTDIR\ClipSync.exe"
	Delete "$INSTDIR\ClipSync.ico"
	Delete "$INSTDIR\${UNINSTEXE}"
	RMDir "$INSTDIR"

	; Shortcuts.
	Delete "$SMPROGRAMS\ClipSync\ClipSync.lnk"
	Delete "$SMPROGRAMS\ClipSync\Uninstall ClipSync.lnk"
	RMDir "$SMPROGRAMS\ClipSync"
	Delete "$DESKTOP\ClipSync.lnk"

	; Registry: start at login, the Apps entry, notification registration and
	; the notification settings Windows keeps per app.
	DeleteRegValue HKCU "${RUNKEY}" "ClipSync"
	DeleteRegKey HKCU "${UNINSTKEY}"
	DeleteRegKey HKCU "${AUMIDKEY}"
	DeleteRegKey HKCU "Software\Microsoft\Windows\CurrentVersion\Notifications\Settings\${APPID}"

	; Settings, secret, log and received files; what Fyne (the GUI toolkit) keeps.
	RMDir /r "$APPDATA\clipsync"
	RMDir /r "$LOCALAPPDATA\clipsync"
	RMDir /r "$APPDATA\fyne\${APPID}"
	RMDir "$APPDATA\fyne"
	RMDir /r "$LOCALAPPDATA\fyne\${APPID}"
	RMDir "$LOCALAPPDATA\fyne"

	; Firewall rules Windows adds if this PC ever ran ClipSync as the server.
	; Removing them needs admin rights; without them this does nothing.
	nsExec::Exec 'netsh advfirewall firewall delete rule name=all program="$INSTDIR\ClipSync.exe"'
	Pop $0
SectionEnd
