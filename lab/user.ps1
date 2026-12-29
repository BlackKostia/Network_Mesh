# As the user at the screen, without the administrator's rights: opens the shortcut.
. C:\OEM\say.ps1
Say "the user, administrator now: $([bool](whoami /groups | Select-String 'S-1-16-12288'))"
Start-Process (Get-Item 'C:\ProgramData\Microsoft\Windows\Start Menu\Programs\Restore the internet*.lnk').FullName
