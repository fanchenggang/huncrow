!include "WinMessages.nsh"

; The executable is named after the "name" field in mygo.json.
!define HUNCROW_EXE "Huncrow.exe"

LangString HuncrowPathUpdateError ${LANG_ENGLISH} "Could not update the current user's PATH in HKCU\Environment."
LangString HuncrowPathUpdateError ${LANG_SIMPCHINESE} "无法更新 HKCU\Environment 中当前用户的 PATH。"
LangString HuncrowPathUpdateError ${LANG_TRADCHINESE} "無法更新 HKCU\Environment 中目前使用者的 PATH。"
LangString HuncrowPathBroadcastError ${LANG_ENGLISH} "Could not notify other applications of the PATH change."
LangString HuncrowPathBroadcastError ${LANG_SIMPCHINESE} "无法通知其他应用 PATH 已更改。"
LangString HuncrowPathBroadcastError ${LANG_TRADCHINESE} "無法通知其他應用程式 PATH 已變更。"
LangString HuncrowPathExecutableMissing ${LANG_ENGLISH} "Skipped PATH cleanup because ${HUNCROW_EXE} is missing."
LangString HuncrowPathExecutableMissing ${LANG_SIMPCHINESE} "由于找不到 ${HUNCROW_EXE}，已跳过 PATH 清理。"
LangString HuncrowPathExecutableMissing ${LANG_TRADCHINESE} "因為找不到 ${HUNCROW_EXE}，已略過 PATH 清理。"
LangString HuncrowOpenWith ${LANG_ENGLISH} "Open with Huncrow"
LangString HuncrowOpenWith ${LANG_SIMPCHINESE} "通过 Huncrow 打开"
LangString HuncrowOpenWith ${LANG_TRADCHINESE} "透過 Huncrow 開啟"

; NSIS strings are limited to 1024 characters. Let the app edit longer PATH values.
!macro HuncrowEditUserPath operation
  Push $0
  !if "${operation}" == "remove"
    IfFileExists "$INSTDIR\${HUNCROW_EXE}" huncrow_path_execute
    DetailPrint "$(HuncrowPathExecutableMissing)"
    Goto huncrow_path_done
  huncrow_path_execute:
  !endif

  nsExec::Exec '"$INSTDIR\${HUNCROW_EXE}" --installer-user-path ${operation}'
  Pop $0
  StrCmp $0 "0" huncrow_path_notify
  DetailPrint "$(HuncrowPathUpdateError) ($0)"
  !if "${operation}" == "add"
    MessageBox MB_OK|MB_ICONEXCLAMATION "$(HuncrowPathUpdateError)" /SD IDOK
  !endif
  Goto huncrow_path_done

  huncrow_path_notify:
    ClearErrors
    SendMessage ${HWND_BROADCAST} ${WM_SETTINGCHANGE} 0 "STR:Environment" /TIMEOUT=1000
    IfErrors 0 huncrow_path_done
    DetailPrint "$(HuncrowPathBroadcastError)"
  huncrow_path_done:
    Pop $0
!macroend

; Explorer's context menu of files, folders and the background of a folder
; (Windows 11 lists it under "Show more options"). Files open in the active
; window; "%V\." keeps the drive root "C:\" from ending its argument with an
; escaped quote.
!define HUNCROW_MENU "shell\Huncrow"
!macro HuncrowContextMenu class arguments
  WriteRegStr HKCU "Software\Classes\${class}\${HUNCROW_MENU}" "" "$(HuncrowOpenWith)"
  WriteRegStr HKCU "Software\Classes\${class}\${HUNCROW_MENU}" "Icon" '"$INSTDIR\${HUNCROW_EXE}"'
  WriteRegStr HKCU "Software\Classes\${class}\${HUNCROW_MENU}\command" "" '"$INSTDIR\${HUNCROW_EXE}" ${arguments}'
!macroend

!macro HuncrowContextMenus
  !insertmacro HuncrowContextMenu "*" '-r -- "%1"'
  !insertmacro HuncrowContextMenu "Directory" '-- "%1"'
  !insertmacro HuncrowContextMenu "Directory\Background" '-- "%V\."'
  System::Call 'shell32::SHChangeNotify(i 0x08000000, i 0, p 0, p 0)'
!macroend

!macro HuncrowRemoveContextMenus
  DeleteRegKey HKCU "Software\Classes\*\${HUNCROW_MENU}"
  DeleteRegKey HKCU "Software\Classes\Directory\${HUNCROW_MENU}"
  DeleteRegKey HKCU "Software\Classes\Directory\Background\${HUNCROW_MENU}"
  System::Call 'shell32::SHChangeNotify(i 0x08000000, i 0, p 0, p 0)'
!macroend

!macro customInstall
  !insertmacro HuncrowEditUserPath add
  !insertmacro HuncrowContextMenus
!macroend

!macro customUnInstall
  !insertmacro HuncrowEditUserPath remove
  !insertmacro HuncrowRemoveContextMenus
!macroend
