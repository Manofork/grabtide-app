; Built by build.sh, which passes NAME, ID, VERSION, PUBLISHER, CONTACT, SRC and OUT.
Unicode true
SetCompressor /SOLID lzma
RequestExecutionLevel user
!include MUI2.nsh
!include x64.nsh
!include FileFunc.nsh
!include LogicLib.nsh
Var WasRunning

; Files in use cannot be overwritten, but Windows lets them be renamed.
!macro Replace FILE
  Delete "$INSTDIR\${FILE}.old"
  ClearErrors
  Delete "$INSTDIR\${FILE}"
  ${If} ${Errors}
    Rename "$INSTDIR\${FILE}" "$INSTDIR\${FILE}.old"
    Delete /REBOOTOK "$INSTDIR\${FILE}.old"
  ${EndIf}
!macroend

; The browser keeps the link program running and starts it again when needed.
!macro StopPrograms
  IfFileExists "$INSTDIR\${NAME}.exe" 0 +2
    ExecWait '"$INSTDIR\${NAME}.exe" --quit'
  nsExec::Exec 'taskkill /F /T /IM "${NAME}.exe"'
  Pop $0
  nsExec::Exec 'taskkill /F /IM "${ID}-host.exe"'
  Pop $0
!macroend

; Folders such as Program Files need administrator rights. Start again with
; them, once. ARGS go to the new copy.
!macro NeedWritable PROGRAM ARGS
  CreateDirectory "$INSTDIR"
  ClearErrors
  FileOpen $0 "$INSTDIR\write.test" w
  ${If} ${Errors}
    ${GetParameters} $1
    ClearErrors
    ${GetOptions} $1 "/ELEVATED" $2
    ${IfNot} ${Errors}
      MessageBox MB_ICONSTOP "The folder $INSTDIR cannot be changed. Choose another folder." /SD IDOK
      Abort
    ${EndIf}
    StrCpy $3 ""
    ${If} ${Silent}
      StrCpy $3 "/S"
    ${EndIf}
    ClearErrors
    ExecShell "runas" "${PROGRAM}" `/ELEVATED $3 ${ARGS}`
    ${If} ${Errors}
      MessageBox MB_ICONEXCLAMATION "Windows permission is needed to use the folder $INSTDIR." /SD IDOK
      Abort
    ${EndIf}
    Quit
  ${EndIf}
  FileClose $0
  Delete "$INSTDIR\write.test"
!macroend
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\${ID}"

Name "${NAME}"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\${NAME}"
InstallDirRegKey HKCU "${UNKEY}" "InstallLocation"
VIProductVersion "${VERSION}.0"
VIAddVersionKey ProductName "${NAME}"
VIAddVersionKey CompanyName "${PUBLISHER}"
VIAddVersionKey FileDescription "${NAME} setup"
VIAddVersionKey FileVersion "${VERSION}"
VIAddVersionKey LegalCopyright "${PUBLISHER}"

!define MUI_ICON "${ICON}"
!define MUI_UNICON "${ICON}"
!define MUI_FINISHPAGE_RUN
!define MUI_FINISHPAGE_RUN_FUNCTION StartApp
!define MUI_FINISHPAGE_RUN_TEXT "Start ${NAME}"
!define MUI_FINISHPAGE_TEXT "${NAME} is installed. When it opens, choose Set up browser to add the Chrome extension."
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipWhenElevated
!insertmacro MUI_PAGE_WELCOME
!define MUI_PAGE_CUSTOMFUNCTION_PRE SkipWhenElevated
!define MUI_PAGE_CUSTOMFUNCTION_LEAVE CheckFolder
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_ICONSTOP "${NAME} needs 64 bit Windows 10 or later."
    Abort
  ${EndIf}
FunctionEnd

Function SkipWhenElevated ; the choices were made before the restart
  ${GetParameters} $1
  ClearErrors
  ${GetOptions} $1 "/ELEVATED" $2
  ${IfNot} ${Errors}
    Abort
  ${EndIf}
FunctionEnd

Function CheckFolder
  !insertmacro NeedWritable "$EXEPATH" "/D=$INSTDIR"
FunctionEnd

Function StartApp ; through Explorer, so that it never runs as administrator
  Exec '"$WINDIR\explorer.exe" "$INSTDIR\${NAME}.exe"'
FunctionEnd

Section
  !insertmacro NeedWritable "$EXEPATH" "/D=$INSTDIR"
  StrCpy $WasRunning 0
  IfFileExists "$LOCALAPPDATA\${NAME}\run.json" 0 +2
    StrCpy $WasRunning 1
  !insertmacro StopPrograms
  SetOutPath "$INSTDIR"
  !insertmacro Replace "${NAME}.exe"
  !insertmacro Replace "${ID}-host.exe"
  File "${SRC}/${NAME}.exe"
  File "${SRC}/${ID}-host.exe"
  File "${SRC}/LICENSES.txt"
  SetOutPath "$INSTDIR\extension"
  File /r "${SRC}/extension/*.*"
  SetOutPath "$INSTDIR"
  ExecWait '"$INSTDIR\${NAME}.exe" --register'
  CreateShortCut "$SMPROGRAMS\${NAME}.lnk" "$INSTDIR\${NAME}.exe"
  CreateShortCut "$DESKTOP\${NAME}.lnk" "$INSTDIR\${NAME}.exe"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKCU "${UNKEY}" "DisplayName" "${NAME}"
  WriteRegStr HKCU "${UNKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNKEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKCU "${UNKEY}" "Contact" "${CONTACT}"
  WriteRegStr HKCU "${UNKEY}" "DisplayIcon" "$INSTDIR\${NAME}.exe"
  WriteRegStr HKCU "${UNKEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNKEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNKEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNKEY}" "NoRepair" 1
  ${If} ${Silent}
  ${AndIf} $WasRunning = 1
    Call StartApp
  ${EndIf}
SectionEnd

Function un.onInit
  !insertmacro NeedWritable "$INSTDIR\uninstall.exe" ""
FunctionEnd

Section Uninstall
  !insertmacro StopPrograms
  ExecWait '"$INSTDIR\${NAME}.exe" --unregister'
  Delete "$SMPROGRAMS\${NAME}.lnk"
  Delete "$DESKTOP\${NAME}.lnk"
  RMDir /r "$INSTDIR\extension"
  !insertmacro Replace "${NAME}.exe"
  !insertmacro Replace "${ID}-host.exe"
  Delete "$INSTDIR\LICENSES.txt"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNKEY}"
  MessageBox MB_YESNO|MB_ICONQUESTION "Also remove your ${NAME} settings and download list? Downloaded files are kept either way." /SD IDNO IDNO keep
    RMDir /r "$LOCALAPPDATA\${NAME}"
  keep:
SectionEnd
