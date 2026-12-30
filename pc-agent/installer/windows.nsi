; Frunicate Agent — Windows installer.
;
; Per-user install: no administrator rights and no UAC prompt, which matters for
; a tool someone installs on their own machine. Autostart and the desktop
; shortcut are optional components, both off by default: the agent currently
; runs diagnostics from the command line, and silently starting it at login
; before it has a tray UI would be surprising.

!include "MUI2.nsh"
!include "LogicLib.nsh"

!ifndef VERSION
  !define VERSION "0.0.0"
!endif

!define APPNAME "Frunicate Agent"
!define APPEXE "frunicate-agent.exe"
!define REGROOT "Software\Frunicate\Agent"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\FrunicateAgent"

Name "${APPNAME}"
OutFile "frunicate-agent-setup-windows-x64-${VERSION}.exe"
InstallDir "$LOCALAPPDATA\Frunicate"
InstallDirRegKey HKCU "${REGROOT}" "InstallDir"
RequestExecutionLevel user
Unicode true
SetCompressor /SOLID lzma

!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APPEXE}"
!define MUI_FINISHPAGE_RUN_TEXT "Проверить агент (откроется окно консоли)"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "Russian"
!insertmacro MUI_LANGUAGE "English"

Section "Агент Frunicate" SecAgent
  SetOutPath "$INSTDIR"
  File "${APPEXE}"

  WriteUninstaller "$INSTDIR\uninstall.exe"

  CreateDirectory "$SMPROGRAMS\Frunicate"
  CreateShortCut "$SMPROGRAMS\Frunicate\Frunicate Agent.lnk" "$INSTDIR\${APPEXE}"
  CreateShortCut "$SMPROGRAMS\Frunicate\Удалить Frunicate Agent.lnk" "$INSTDIR\uninstall.exe"

  WriteRegStr HKCU "${REGROOT}" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${REGROOT}" "Version" "${VERSION}"

  WriteRegStr HKCU "${UNINSTKEY}" "DisplayName" "${APPNAME}"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTKEY}" "Publisher" "Frunicate"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayIcon" "$INSTDIR\${APPEXE}"
  WriteRegStr HKCU "${UNINSTKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINSTKEY}" "NoRepair" 1
SectionEnd

Section /o "Автозапуск при входе в систему" SecAutostart
  WriteRegStr HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "FrunicateAgent" '"$INSTDIR\${APPEXE}"'
SectionEnd

Section /o "Ярлык на рабочем столе" SecDesktop
  CreateShortCut "$DESKTOP\Frunicate Agent.lnk" "$INSTDIR\${APPEXE}"
SectionEnd

Section "Uninstall"
  ; Autostart first: leaving a Run entry behind would point at a deleted exe.
  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "FrunicateAgent"

  Delete "$INSTDIR\${APPEXE}"
  Delete "$INSTDIR\${APPEXE}.new"
  Delete "$INSTDIR\${APPEXE}.old"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"

  Delete "$SMPROGRAMS\Frunicate\Frunicate Agent.lnk"
  Delete "$SMPROGRAMS\Frunicate\Удалить Frunicate Agent.lnk"
  RMDir "$SMPROGRAMS\Frunicate"

  Delete "$DESKTOP\Frunicate Agent.lnk"

  DeleteRegKey HKCU "${REGROOT}"
  DeleteRegKey HKCU "${UNINSTKEY}"
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecAgent} "Программа удалённого управления этим компьютером: захват экрана и ввод мыши и клавиатуры по команде из браузера. Запускается из командной строки, интерфейс пока в разработке."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecAutostart} "Запускать агент при входе в систему. Пока у агента нет значка в трее, включайте это осознанно."
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop} "Добавить ярлык на рабочий стол."
!insertmacro MUI_FUNCTION_DESCRIPTION_END
