# Changes

## 0.32.0

- Windows and Linux: a new separate program “Restore the internet (Netmost)” in the menu of programs. It turns off “No internet without a VPN” even if Netmost itself is broken and does not open. It changes nothing without your permission, so the protection stays strict
- Windows: when a program has a VPN of its own, the names of sites that it opens go through that VPN too. Until now Windows itself looked them up, and your usual provider could see them. Names of devices at home and names in networks of other VPNs work as before. The window says honestly what your provider can still see
- Windows: if Netmost is damaged, removing it now opens the internet too
- Windows: the installer is made with a newer NSIS, and the list of programs is read more reliably
- Mac: sometimes the background service did not get the key of saved passwords at the first try. Now it does
- Android: a ZeroTier network with an unusual IPv6 route no longer closes the app

## 0.31.0

- A new arrangement, with every function still here. After the update the program shows what is where now. Pauses of the internet, “VPN for home” and “Site history” are together on the new page “At home”. “Bridges” are now “Access for others”, “Diagnostics” is now “Why doesn't it work?”, and “For all programs” is now “Open devices by name”
- The more difficult settings are folded under “For experienced users”. “Advanced mode” in “Settings” keeps them all open, and shows the full form of a bridge and MAC addresses in lists at once
- A new bridge in three questions: which device, what on it is needed, and for whom. The form with all fields is still there
- A bridge can open several ports, for example 5000-5010, 27015, and work until a chosen date and time. There is a button “Make a copy”
- “At home”: rules for experienced users. A device can be blocked by MAC or IP even if it is not in the network now
- The menu “⋯” next to a device is divided into groups, and the help explains the new places
- Windows: “VPN for home” works again. We found and repaired the fault that could take the internet away from the computer while it shared a VPN. While you share a VPN, the computer itself uses the internet through it too
- Windows: if a single program has a VPN of its own, and another WireGuard takes the whole internet as two halves, that one no longer stops
- Windows: devices can go through your computer without a VPN too. This is the choice “Without the VPN” on the tab “VPN for home”. “Site history” through this computer now works on Windows as well, with a VPN or without it
- Windows: a WireGuard network that shares addresses with another VPN sometimes did not turn on at the first try. Now the program tries again by itself

## 0.30.0

- Passwords of routers, sign-ins to networks and keys are now stored encrypted, and the system holds the key to them: Windows, the Keychain on a Mac, or the password store of Linux. The program encrypts what was saved before by itself. “Settings” show how things are, and the help says honestly what this protects from and what not
- “Site history”, a new tab on the page “Devices”: which sites chosen devices in your home network open, such as a child's phone. The program shows by itself where this is possible. It works through this computer with any router (on Linux, not on Windows yet), or through the router itself: OpenWrt, and ASUS and MikroTik with trial support. Only the names of sites and the time are visible, not pages, messages or passwords
- “Site history” is off until you turn it on yourself. There is no hidden mode: everybody at home can open a page that says it is on. The list is only on your computer and deletes itself
- Linux: “VPN for home” through a router with OpenWrt: sites that have IPv6 open on the chosen devices without a wait. IPv6 stays closed for them, so that nothing gets past the VPN, and the rest of the home is not affected
- Linux: “VPN for home”: if the numbers are typed into the device itself, the program says exactly how to check whether it gets past the VPN with IPv6, and what to do. Devices that the router leads no longer have this warning
- Linux and Windows: two VPNs with the same settings but different servers work together (in Windows only WireGuard so far). In the window “What goes through which VPN” you choose which programs use each of them and where the rest of the internet goes. Before, two WireGuard networks that take the whole internet could stop it completely, and in Windows a second one with the same address did not turn on
- Linux and Windows: two such VPNs were tried on Ubuntu 22.04 and 24.04 and on Windows Server 2022 and 2025 in GitHub's machines. Not checked yet: real sleep and restart of a computer, Windows 10 and 11 at home, computers with ARM, internet through PPPoE, networks with IPv6. If something goes wrong, turn one of the two VPNs off and write to us
- Linux: when a VPN from a `wg-quick` file takes the whole internet, a second one like that does not turn on and leave you without a connection. The program says how to use both
- Windows: when the server of a second VPN gives OpenVPN the address that another VPN already has, the program says so and does not turn it on. Before, it looked connected but did not work
- Linux: with “For all programs”, device names also work on systems without the service systemd-resolved, such as Debian. Only addresses opened there before. The program does not change the computer's DNS, and takes its entries out when it is closed
- Linux: devices can go through your computer without a VPN too. This is the choice “Without the VPN” on the tab “VPN for home”
- Android: sign-ins to networks and keys are now stored encrypted, and the phone itself holds the key to them. The app encrypts what was saved before by itself

## 0.29.0

- "Devices": next to your router you can see whether it has internet. If the router itself has no connection, the program says so instead of "Has internet" next to every device
- "Devices": a second router and other devices whose address was typed in by hand are no longer marked "The router does not see it" while they are in the network
- "Devices": a phone connected through a second router or a Wi-Fi repeater no longer looks like one more TP-Link device. Before a pause the program warns that it may affect everybody connected there
- The timetable of pauses shows the same names of devices as the page "Devices", and "New" no longer hides the state of the internet
- The button "Test" next to a device no longer disappears once a router is connected. It is in the "⋯" menu too
- Before a pause the program says that the TL-WR845N and similar routers may let open connections pass, such as Google search, and how to cut them. If the network has IPv6, which these routers do not block, it warns about that too
- OpenWrt routers: a pause cuts off what is already open at once, even if acceleration (flow offloading) is on in the router. Before, open sites, videos and games could go on. The same for pauses by timetable
- MikroTik routers: at the start of a pause the program asks the router to end open IPv6 connections too
- For brands where we have not checked yet whether a pause cuts off what is open, the program says so and tells what to do
- The MAC address of a device: the page “Devices”, the menu “⋯”, with a button to copy it. It is there for devices of your Wi-Fi or cable network and in ZeroTier. For Tailscale and NetBird it appears if the device was in the same home network as the computer. You can also search by a MAC address
- If the clock of the computer was ahead and has been put right since, a WireGuard server may not answer for a long time. The program now notices that and says when the link comes back and how to avoid the wait
- The icon by the clock explains its orange mark: point at it to see which network or bridge needs attention. Short breaks, for example right after the computer was asleep, no longer cause the mark
- The full list of routers that can pause the internet: in the help, in the window “Add a router” and on the site. It also tells what has been checked and what to do if your model is missing
- “Add a router” for a FRITZ!Box: the hint under the field “User” was only an internal name
- “Devices”, “Files”: a new button “Send to a device”. A file can be sent from here at once, without looking for the device in the whole list
- The button “Open access” next to devices on the page of a network is now called “Actions”, because its menu has everything: a check, connecting, files, access
- Switches and question marks are easier to hit, and devices that are off are easier to read in the list
- Help: each VPN in short, in plain words: what it is, whom it suits and what you need to connect
- “Devices”, the menu “⋯” next to a device, “Through this computer…”: the program says whether it can lead this device through your computer and VPN automatically, and if not, why and what to do instead. All the ways, the routers and what happens while the computer is off are in the help and the manual
- The window of a pause warns if the device reaches the internet through the computer: then the router does not see it, and the pause does not act on it
- Linux: “VPN for home” with a router that runs OpenWrt: there is nothing to type into the devices. The router sends the chosen devices through the computer, or connects to the VPN by itself with your WireGuard file, and then the computer can be off
- Windows: “VPN for home” is turned off for now. While the program shared a VPN, the VPN itself or the internet of the computer could stop working. After the update the internet of the computer works as usual. On a television or console into which you typed the numbers, choose “Automatic”, or it has no internet. “VPN for home” comes back once we have repaired it. On Linux it works
- Linux and Mac: if nothing has come from a WireGuard network yet, the program no longer says “Connected”. It says that there is no link, and what to check. On Windows “Connected” is gone in that case too
- Linux: the quick window by the clock appears in its place at once. The first time after a start it used to show up in the middle of the screen for a moment
- Linux: the grey icon by the clock, when all networks are off, is no longer spoiled by specks
- Linux Mint: the icon by the clock does not become empty after the size of the panel changes
- Linux: the icon by the clock comes back by itself if the panel was not ready to take it while you were logging in. It could stay away until the program was started again
- Linux: “VPN for home” can make a separate Wi-Fi network for a television, console or phone. The program checks by itself whether the Wi-Fi adapter can do that
- Android: in the window of a device the buttons “Check the connection” and “Open in the browser” are now above the addresses

## 0.28.0

- The program is now called Netmost. It is the same program: updates come as before, and your networks, rules, autostart and settings stay. Only the name and its lettering in the window are new
- "Statistics": the "View" button next to "Clear" shows everything that the program has saved on the computer, and where that file is
- The program tells you when any VPN breaks off, not only Tailscale: WireGuard, OpenVPN, ZeroTier or NetBird. If the whole internet went through it, you also hear that the internet now goes without it
- You can see when a VPN is on but its server has stopped answering
- “What has to open” on the page of a network: add a site or device that matters to you, and the program checks by itself whether it opens, and tells you if it stops
- Windows and Linux: “VPN for home” on the page “Devices”. A television, console or phone uses the internet through the VPN of your computer, and you install nothing on it. The program shows which four numbers to type into the network settings of the device, and tells you when it has connected. If the VPN drops, the device has no internet instead of going directly
- Windows and Linux: a VPN that broke off comes back by itself, also after the computer was asleep or the Wi-Fi was gone. What you have turned off yourself stays off. You can turn this off on the page of the network
- Android: the app no longer asks for the permission to install other apps, to give Google Play Protect less reason for suspicion: it wrongly called the file of version 0.27.0 harmful. The button “Download” in “Updates” opens the file of the new version in the browser, and then Android itself installs it

## 0.27.0

- A dark theme, a light one, or the same as the system: "Settings", "Appearance". The frame of the window changes together with the pages
- The program is fully bilingual, and a new language is now easy to add. At its first start it speaks the language of your system (it used to be always Ukrainian), and it writes dates and times as in your country
- The user manual on the site is now in English too, with pictures of the English program
- Windows: the system asks for permission only once, when the program is installed or updated. After that, networks, rules for programs, “No internet without a VPN” and updates work without questions. A confirmation remains where it protects you: to show WireGuard keys, to remove a network of another program, to turn on remote desktop, to turn on work before anyone logs in. Other programs that run in your name can now change networks through Network_Mesh without a question too. To have Windows ask each time, turn that on in “Settings”
- Windows: WireGuard networks that already run as a service are listed in "Networks" at once, without "Find all". So are those whose file is not in the folder of the WireGuard program: you can turn them on and off and lead bridges and programs through them
- Windows: if the same WireGuard network runs twice, the program warns you and lets you keep it only in Network_Mesh
- Windows: you can see when a WireGuard network is connected but nothing has come from it yet
- Windows: "Only for chosen programs" no longer takes away the way to the devices of a WireGuard network
- Windows: a WireGuard network that was added in the program comes on more reliably right after it was turned off or changed, also on computers with ARM
- Windows: a way around one more error in the driver of WireGuard, which could sometimes stop the computer with a blue screen when the last WireGuard network was turned off. The driver now stays loaded until Windows shuts down
- Windows: when you change the server or other lines of an OpenVPN network, the saved password is forgotten, and the program asks for it again
- Linux: the corners of the window are slightly round on all sides, and the title bar has the colors of the program. The quick window by the clock is round as well
- Linux: the program recognises the dark theme of the system also where it stayed light before, for example in Linux Mint with colored themes
- Android: a dark theme, a light one, or the same as the phone: "More", "Appearance"
- Android: the "Networks" page now also has the connections of the phone itself: Wi-Fi, mobile data, cable, hotspot and the VPN of another app. It shows which one is in use, whether it has internet, its address, router and DNS
- Android: from Android 13 on, you can choose the language of the app apart from that of the phone: "More", "Language"

## 0.26.1

- Windows: a new WireGuard driver. With the old one, the computer sometimes stopped with a blue screen when a WireGuard network that was added in the program itself was turned on or changed. If you have such a network, please update

## 0.26.0

- Windows: OpenVPN networks no longer need a separate program. Add an .ovpn file, turn the network on, and it works, after a restart too. Inside is the real OpenVPN engine, so old servers and files with unusual settings work as well
- Windows: if the server asks for a name, a password, a confirmation code or the password of a key, Network_Mesh asks for it in its own window and can remember it
- Windows: turning such networks on and off needs no permission of the administrator. Several OpenVPN networks work at once
- Windows: the server, the sign-in, routes, DNS and the other lines of the file are changed in the "Edit" window. If you don't confirm a change within a minute, the old settings come back
- Windows: networks that are already in the OpenVPN program go on working as before
- "What's new" in "Settings", under "About": the changes of every version, right in the program. What concerns other systems is folded away
- After an update, the program says by itself what has changed since the version you had
- What a new version brings can be read before you install it, without opening GitHub
- Android: "What's new" is in "More", and after an update on the "Networks" page
- Before it ends, the program asks whether to quit and shows what stops (networks, bridges, links for guests) and what goes on. You can hide it in the tray from there too. To turn the question off: "Settings", "Ask before quitting"
- Android: "About" shows the same as on the computer: the developer, the thanks to Oleksandr Syzko for ideas and help, and the address for mail

## 0.25.0

- Windows and Linux: a new protection, "No internet without a VPN", on the page "Apps and sites". You choose the VPNs through which the computer may reach the internet, and everything else is closed. If the VPN drops, nothing goes directly, not even after a restart or while Network_Mesh is closed
- To sign in to the Wi-Fi of a hotel or a café, the internet can be opened for 10 minutes. Then it closes by itself
- Android: an update goes on even if Android restarted the app right after you allowed the installation
- Windows: WireGuard networks no longer need a separate program. Add a file or the settings, turn the network on, and it works, after a restart too
- Windows: the settings of a WireGuard network are changed in the same "Edit" window as on Linux: addresses, keys, DNS, MTU, port, server and the networks behind it. Windows asks for the administrator's permission once. If you do not confirm the change within a minute, the previous settings return
- Windows: networks that are already in the WireGuard program go on working, and they can be changed here too
- "Add a network": the program checks by itself whether the computer has what ZeroTier, NetBird or OpenVPN needs. If not, it says so, offers "Download and install", and then goes on adding the network
- Programs come only from official sources, and on Linux their signature is checked. On a Mac, the page of the program opens
- If NetBird is there but its service does not run, it can be started from here
- NetBird stands in "Networks" next to the others: switch, devices, subnets behind them, bridges, sites, modes and statistics. If the NetBird program is already connected, its network appears by itself
- "Add", "A NetBird account or key": sign-in in the browser, a setup key, and a server of your own
- Android: every app can go through its own network, for example Telegram through one VPN and the browser through another. See the page "Internet", "A separate way for apps"
- Android: if the network of an app is gone, the app stays without internet instead of going directly
- Android: TVs and printers in your Wi-Fi stay reachable while the whole internet goes through a VPN, on Android 8–12 too
- Windows: a second copy of Network_Mesh with other settings no longer takes the protection away from programs that go through their own network
- "Statistics": every connection says whose traffic it shows. Ethernet, for example, shows only this computer and not the whole network
- "About": a list of the works of others in the program, with the full texts of their licenses
- Linux: an update no longer stops with the error "Unable to fetch some archives". The program refreshes the package lists itself and tries again
- "Install" always takes the newest version, even if the window has been open for days
- Windows: fixed a rare crash of the service while it renewed the protection rules of programs
- Linux: the window switcher (Alt+Tab) and the panel no longer show an empty icon instead of the program's own
- "Apps and sites": the window of a site has the right title again
- Windows: if you decline in the administrator's window, the program explains it in plain words

## 0.24.0

- Programs of Russian origin are not supported, and there are no plans for them: the list with its sources is in `ORIGIN.md`, and in short in the help. The separate setting for Yandex Browser in the rules for programs is gone
- Windows: the rule "a program through its own network" now works for any program, however it was opened. Before, only browsers obeyed it
- Windows: when the VPN has dropped or Network_Mesh is closed, a program with a rule has no connection. Nothing goes directly
- Windows: a WireGuard or OpenVPN network has a new switch, "Only for chosen programs". With it, several ordinary VPNs work at once. Without it, two WireGuard networks left the computer with no internet at all
- "WireGuard settings": the program makes the keys itself. The public key is shown at once, to copy and send to whoever runs the server, and the private one stays on the computer. No terminal or other program is needed for that any more. MTU and the local port can be set right away, under "More settings"
- You can see which networks turn on by themselves after a restart of the computer: there is a mark next to the name on the page "Networks" and in the quick window. The network itself says what to do to have it turn on by itself
- "About": thanks to Oleksandr Syzko for additional ideas and help with development

## 0.23.0

- A new window "Add a program": first tiles of programs with their icons, then networks as cards, and each says what will go through it. A new program can be saved and started at once
- Windows: the list has all programs of the Start menu, for example Telegram or Steam
- Programs can be found by their Ukrainian or English name, and browsers come first. Before, Firefox on Linux was lost at the end of the list under its Ukrainian name
- For a program with a Tailscale or Headscale network, you see at once that ordinary sites go directly, and what to do to have all its internet go through the VPN

## 0.22.0

- "Find nearby" finds phones with a dark screen: it waits longer for them and asks again only those that are silent
- The program asks the router of your network for the names of phones, even if the computer uses another name server
- A device that hides its hardware address and says nothing about itself is marked "Possibly a phone" instead of showing only an address or the name of a network card
- Devices behind a second router or a Wi-Fi extender no longer pass for its maker: you see that they are connected through another router
- An address that the program Radmin VPN or Hamachi makes up is no longer shown as a router
- A device that was found nearby stays in the list even when it falls asleep: you see when it was last there
- Below the list of devices there is now "Find out why": enter the address of a phone, and the program says why it cannot be seen, for example because of a second router with a network of its own or a guest Wi-Fi
- "Turn off the internet…" is in the menu of every device of the home network, even if the router has not been added yet. The program explains what to do, helps to add the router and offers the pause right away
- Before a pause for a device that shares its connection, the program explains whom it will affect: behind a separate router everybody loses the internet, behind an access point or a Wi-Fi extender nobody does
- Pauses of the internet work with older TP-Link routers too: TL-WR740N, 741ND, 840N, 841N, 845N, 940N, Archer C20, C50 and similar. Checked with the real firmware of TL-WR740N, TL-WR841N and TL-WR845N in a virtual router
- Trial support for Linksys (Velop, EA, WRT AC) and UniFi (Dream Machine, Dream Router, Cloud Gateway)
- Linux: together with an OpenVPN network, its keys and certificates that the system saved in the user's folder are removed too, unless another network needs them
- Windows: if a file that an OpenVPN file needs is missing next to it, the program does not copy only half of them
- Windows and macOS: a file that came from another device has the same mark as one downloaded from the internet, so the system warns before it starts a program from it

## 0.21.0

- Pauses of the internet for devices, for example those of children. Add your router in "Devices", and every device gets "Pause…": for 1, 2 or 3 hours, until the morning, until a time you choose, or until you turn it on yourself
- A timetable for the group "Children": the internet goes off and on by itself on the days and hours you choose. If you wish, the same for new devices, in case a phone changes its address
- Supported are TP-Link and Mercusys, Xiaomi and Redmi, MikroTik (RouterOS 7), ASUS, Keenetic, OpenWrt 22.03 and newer, Netgear and FRITZ!Box. Only OpenWrt was checked on a real system, the others on imitations, so they are marked as trial. The password of the router is stored only on this computer and does not get into a backup
- The help has step-by-step instructions for pauses of the internet and a separate page "The pause of the internet did not work"
- A network that the official Tailscale program holds can now be turned on and off right here: on the page "Networks", in "Overview", in the quick window, in the menu of the icon and in modes. Linux may ask for the administrator's password. Modes made earlier leave it alone
- Networks that belong to the system and not to Network_Mesh are marked "System", with an explanation of where to change their settings
- The network of the official Tailscale does not leave the list when it is off
- The program could, rarely, crash if a Tailscale or Headscale network was turned off just while it was connecting. Fixed, for Android too
- Windows: remote desktop and SSH work even if another program has damaged the system variable PATH. If the computer has no "Remote Desktop Connection", the program explains it and offers to download it from Microsoft
- Windows: "Settings" shows whether the desktop of this computer can be opened from other devices, and what is missing for that. The button "Set up" does everything itself: first it shows what will change, and the access can be turned off in the same place
- Before it connects to a remote desktop, the program asks the device whether it takes such connections. If not, it shows what to check on that computer
- Help: how to open the desktop of a computer with Windows
- Windows: the mode "For all programs" works next to the official Tailscale program. Before, Windows dropped all rules of Network_Mesh because of a shared name, and devices did not open by name
- Windows: if the system does not ask the program for the names of devices, the program repairs that itself, without a restart. If another program is in the way, the known names are written to the system's hosts file for a while. If that does not help either, you see which antivirus the computer has and what to allow in it
- "Find nearby" asks devices twice, so as not to miss a phone that saves its battery
- Quick window: the button "Why does it not work?" is no longer cut off when it has too little room

## 0.20.1

- Windows: the quick window appears right by the clock, without a flash in its old place. It has no title bar, so it cannot be dragged away by accident
- Windows: a maximised window stays so when it is opened again from the icon

## 0.20.0

- The app for Android: several Tailscale, Headscale, WireGuard, OpenVPN and ZeroTier networks at once on a phone. The file is `network-mesh-0.20.0-android-arm64.apk` for modern phones, `arm32` for old ones. Android 8 or newer is needed
- Android: as on a computer, the app finds new versions on GitHub itself, checks their signature and offers to update
- Android: at the first start the app offers to put its icon on the home screen

## 0.19.1

- Linux: the quick window appeared in different places of the screen. Now it opens right by the clock, on whichever side of the screen the panel is, and has no title bar by which it could be dragged away
- Windows: a WireGuard file can be added and removed right in the program, without the WireGuard window
- Windows: ZeroTier networks can be viewed, added, changed and left right in the program
- Windows: with an OpenVPN file, the keys and certificates next to it are added too, and after a crash or a power cut a network no longer looks as if it were on
- Windows: shortcuts in the Start menu for programs with a network of their own
- Windows: "Connect" over SSH opened a window in which nothing could be typed. Fixed, and if the connection fails, the window stays with an explanation
- Remote desktop: every device has a local address of its own, so a saved password does not get to another device. On Windows the program knows the user name at once
- Windows: the program sees that its start at sign-in was turned off in Task Manager, and commands in the terminal show their answer
- A click on a notification opens the window of the program
- Windows: the quick window did not always hide when the big window was maximised, and at a scale of 125% and more it did not appear by the clock. Fixed

## 0.19.0

- Sending files: the "⋯" menu next to a device, "Send a file". In Tailscale and Headscale networks the file goes straight to your device, also to a phone with the official app (Taildrop)
- For WireGuard, OpenVPN, ZeroTier and Wi-Fi the program makes a link and a QR code by which the file is downloaded in a browser. Your computer gives the file out, without servers of others
- The program takes files from your devices into the downloads folder. The folder can be changed, and taking files can be turned off

## 0.18.0

- A quick window by the clock: a click on the icon shows networks with switches, modes and pinned devices. A click outside the window hides it. On a Mac it is in the menu of the icon
- A device can be pinned in its "⋯" menu, to copy its address or connect quickly

## 0.17.0

- "Why does it not work?" in "Diagnostics" and "Overview": enter a site, the name of a device or an address with a port. The program finds the network itself, goes the whole way from the internet to the port and the site, names the cause and shows a button that helps
- The check also sees why an address opens in Network_Mesh but not in other programs: "For all programs" is off, names do not work, or another network takes the address
- If the port is closed, the program shows which common ports of the device are open
- The explanation can be copied and sent to whoever helps you

## 0.16.0

- A damaged settings file no longer keeps the program from starting: it takes the last good copy and says so. The sign-ins to networks are not lost
- A network that has lost its server shows "No link" instead of "Connected". If all of them have, the program suggests checking the internet
- The causes of failures are explained in words: the server was not found, it does not answer, the certificate does not fit, there is something else at the address. The technical text opens separately
- A network that could not start tries again by itself. If its saved sign-in is damaged, there is a button "Sign in again"
- The icon by the clock shows the state: grey when everything is off, with an orange dot when something needs attention
- The window remembers its size
- "Report a problem" prepares a report in which names, addresses and keys are replaced. The program sends nothing by itself
- Fixed: the page "Networks" did not open until you had signed in to a new Tailscale network
- Fixed: on Linux the scroll bar was drawn over dialogs, and a double click selected their title
- If a page cannot be shown, the program says so and offers to send a report
- The program keeps a log in its folder, so the cause of a failure can be found later too
- Keys: Ctrl+F opens the search, Ctrl+1…9 switch pages
- While the window is hidden, it does not load the processor

## 0.15.0

- "Find nearby" shows what the devices are: router, phone, computer, printer, camera, TV, speaker, file storage and so on, with their names, makers and models
- When the kind is not certain, the program writes "Possibly" and explains what it judged by. If a phone hides its maker, you see that too
- The search runs only after you press the button and sends nothing to the internet
- Every device in all networks has an icon of its kind, and you can also search by kind or maker
- Every release now has a digital signature. The program checks it and does not install an update whose files were replaced
- Windows: the file of an update is checked once more with administrator rights right before the installation
- The local proxy and temporary ports work only for the person who started the program, not for other accounts of the computer
- A bridge to a subnet: the limit "only chosen ones" also covers ping, and the answer goes through the network to which the bridge leads
- Control from a browser (`network-mesh serve`): the key is no longer kept in a cookie. After the update, open the address from `network-mesh url` once more
- Restoring from a copy: its bridges are off at first, until you allow them to be turned on

## 0.14.1

- "Networks": the list is grouped by kind, and so is the choice of a network in windows
- The network of the official Tailscale program, tailscale0 before, shows its devices, account and name, like other Tailscale networks
- Linux: if the system does not find short names without a dot, the program notices it, shows a name that works (for example nas.tsm) and explains the cause in "Diagnostics"
- Invitations: a device that had just appeared in the network could press "Open" and get no access. Fixed

## 0.14.0

- All networks are equal. Instead of "Networks" and "Other VPNs" there is now one page, "Networks": Tailscale, Headscale, WireGuard, OpenVPN and ZeroTier in one list, with the technology only as a label next to the name. Wi-Fi, Ethernet and Docker are a separate group below
- For every network you see its address, server, speed, devices and everything that goes through it: bridges, sites, ports, programs, spare ways
- One button, "Add". It asks what you were given: an account, the address of a server, the code of a network, WireGuard settings, or a .conf or .ovpn file
- "Devices" of all networks. If a network does not say who is in it, a device can be added by its address or found nearby
- Sites, local ports and "Connect" work through any network, even when the same address exists somewhere else
- Modes turn all networks on and off. Old modes leave WireGuard, OpenVPN and ZeroTier alone until you add them to the mode
- Bridges and programs remember the connection itself, not the adapter it got this time
- WireGuard and OpenVPN can be removed from the program, and their log can be read
- There is a program for macOS too, a separate .pkg file. The first start and the limits are described in the README
- Windows: the program was checked on real Windows Server 2022 and 2025, together with WireGuard and ZeroTier
- Windows: other devices reach a bridge to one port. Before, the firewall kept them out; now the installer adds a permission for the program
- Windows: a bridge from a network of the computer opens only what it was made for, and goes on working after the VPN has reconnected
- Linux: a bridge from a VPN network goes on working after that VPN has reconnected
- Windows: turning ZeroTier off no longer hangs, and errors with administrator rights explain their cause
- After an update from 0.13.0 you may have to open the window by hand

## 0.13.0

- Several computers in one window: networks, bridges, spare ways, statistics and diagnostics of your other computers. The choice of a computer is at the top of the menu, the permission and the code are in "Settings", "Several computers"
- Computers see each other only through a common Tailscale or Headscale network. The permission is off at first, the access is tied to the device, and a code works once
- `network-mesh share NETWORK` gives a code on a server without a screen
- Fixed mixed-up texts in the windows "Connect", the "Log" of a bridge and restoring from a copy (they appeared in 0.10.0 and 0.11.0)

## 0.12.0

- Invitations: a link or a QR code that opens one service to a guest, for an hour up to a month. "Bridges", "Invitations", or the "⋯" menu next to a device
- A guest sees a site right in the browser. For SSH, a remote desktop or a database, the page shows an address that is open only to the guest's device
- A guest can come from a Tailscale or Headscale network, from Wi-Fi, another VPN or the internet (Tailscale Funnel)
- You can let in only one guest, extend the time or end it earlier. Open connections are then closed too

## 0.11.0

- Single programs: on the page "Apps and sites" you can choose a program and the network through which it goes. Other programs work as always
- On Linux the program gets a network adapter of its own, so no connection or question for a name goes past the rule, and no administrator rights are needed
- Browsers open in a separate profile, so the one for work and the usual one run side by side
- A shortcut in the menu of programs and the command `network-mesh run`
- On Windows the rule works through a proxy: reliably for browsers, while for other programs it depends on them

## 0.10.0

- Spare ways: if several networks lead to a device, join them in "Devices", "Spare ways". When one network does not answer, connections of bridges, ports, programs and the browser go through another by themselves, and return later
- The program compares names and suggests which devices are seen in several networks
- A spare network can be chosen for a site
- The program itself notices equal addresses in different networks and two VPNs that take the whole internet, and offers a remedy. Changes to a VPN are undone after 60 seconds unless you confirm them
- Notifications about moving to a spare way and back
- The line of a device is simpler: rare actions are behind the button "⋯"

## 0.9.2

- The section "About" in the settings: version, developer and email, source code, license and the button "Report a problem". The check for updates is there now too
- The developer is named in the package for Linux and in the installer for Windows

## 0.9.1

- The help covers all kinds of networks equally: Tailscale, Headscale, WireGuard, OpenVPN, ZeroTier, Wi-Fi, Ethernet and Docker. Each has a page of its own with steps, an example and special points
- New topics: a table that compares what they can do, and what to do when networks get in each other's way
- "Overview" shows and switches other VPNs too. Without Tailscale networks the program no longer looks empty
- The sign "?" next to a VPN opens the help for its kind, and for Headscale the program suggests the command that approves routes

## 0.9.0

- A new page, "Statistics": the speed now and the traffic of 5 minutes, an hour, a day and 30 days for Tailscale networks, other VPNs, bridges, ports and networks of the computer
- For Tailscale networks you see the share of every device, the delay to it and the way: directly or through a relay
- The chart shows the numbers under the pointer, opens as a table and marks the time when the program did not run
- "Overview" and the cards of networks show the speed now
- The data is kept only on this computer and can be cleared

## 0.8.0

- The mode "For all programs": one switch, and devices of all networks open by name in any program, not only in the browser. The administrator's password is needed once
- Equal addresses in different networks are no trouble: every device has a lasting address of its own on the computer. The routes of other VPNs and the rest of the internet do not change
- A new layout of the program: "Overview" shows what works and what needs attention, the devices of all networks are on one page, and the access of programs, sites and ports are on the page "Apps and sites"
- The first start leads through the steps: add a network, sign in, open the access
- New help: tasks with steps, drawings, a glossary, a search and buttons that open the page you need. The sign "?" on pages leads to its topic
- Diagnostics checks whether a device is reachable for all programs, and says what is in the way

## 0.7.4

- The list of devices fits into the window: the buttons "Connect" and "Port" no longer hide behind the edge, and devices that are online come first
- Cards of bridges, sites and ports, the map and the windows of settings look right in a small window and with long names
- A change of the settings of a network that is off no longer turns it on
- The buttons that save are always in sight, and Esc does not lose what you typed
- Removing bridges, sites, ports and modes has to be confirmed
- An error of turning a VPN on stays on the screen, and every page reminds you of a change that is not confirmed
- Selected text, the choice by keyboard and open windows are not disturbed when the data is renewed
- The log can be refreshed and copied, messages are seen above windows, and you can be reminded of a new version later

## 0.7.3

- All settings of WireGuard and OpenVPN are now changed in the window of the program, the window of the system is no longer needed
- Long lists of networks are easy to read and change: search, pasting a whole list, checking to which network an address belongs
- WireGuard keys can be shown and copied

## 0.7.2

- Networks and VPNs that are on and off are easy to tell apart: a green dot and a caption mean that the connection works, those that are off are grey
- The colour of dots means the state everywhere, also on the map and next to bridges
- Settings of WireGuard, OpenVPN and ZeroTier: click the name of a connection in the list "Other VPNs", then "Edit"
- Changes to a connection that is on have to be confirmed within a minute, otherwise the previous settings return
- Ukrainian names of connections are no longer shown as question marks

## 0.7.1

- "Other VPNs" shows OpenVPN and WireGuard connections from the network menu of Ubuntu 24.04 and Mint 22
- VPNs that another program started are seen too
- A connection can be added from an `.ovpn` or `.conf` file

## 0.7.0

- Control of WireGuard, OpenVPN and ZeroTier on the page "Networks"
- Updates from the window of the program
- Windows: bridges to a whole device and a subnet from networks of the computer (not checked on real Windows yet)

## 0.6.0

- Diagnostics, map, modes, limits and a log of bridges, SSH and remote desktop, notifications, backup, help
