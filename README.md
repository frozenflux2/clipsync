# ClipSync

Syncs the clipboard between two computers: **text, images, files and folders**, both ways, on macOS, Windows and Ubuntu.

Remote desktop apps like Jump Desktop, AnyDesk, xrdp and VNC usually sync copied text but drop images. ClipSync runs in the menu bar (Mac) or system tray (Windows, Ubuntu) on both machines and syncs the clipboard over its own encrypted connection. Take a screenshot or copy a folder on one machine and paste it on the other.

## Install

| Machine | Installer |
|---|---|
| Mac (Apple silicon or Intel) | `ClipSync-1.2.1.dmg` |
| Windows 10/11 PC | `ClipSync-Setup-1.2.1.exe` |
| Ubuntu 22.04 or later, amd64 (desktop, or a VPS with a remote desktop) | `clipsync_1.2.1_amd64.deb` |

Download them from the [latest release](https://github.com/frozenflux2/clipsync/releases/latest), or build them yourself (see [Build](#build)).

- **Mac:** open the DMG and drag **ClipSync** onto **Applications**. ClipSync runs in the menu bar and doesn't appear in the Dock. The apps aren't notarized. If macOS says it can't verify ClipSync, click **Done**, then go to **System Settings → Privacy & Security**, scroll down, click **Open Anyway** next to ClipSync, and confirm. You only do this once. (Since macOS 15, right-click → Open no longer skips this check.)
- **Windows:** run the setup and click through. It installs for your user only, in `%LocalAppData%\Programs\ClipSync`, with no admin prompt. You can choose whether to start ClipSync at login (on by default) and add a desktop shortcut. ClipSync runs in the system tray, under **^** if Windows hides the icon. The setup isn't code-signed, so if SmartScreen warns, choose **More info → Run anyway**.
- **Ubuntu:** `sudo apt install ./clipsync_1.2.1_amd64.deb`, then open **ClipSync** from the app menu, or run `clipsync`, inside the desktop session. On a VPS, that means inside the xrdp or VNC session, not over SSH. The icon appears in the top bar or panel. Ubuntu's GNOME shows it through the AppIndicator extension, which is on by default, and Xfce, KDE and MATE show it in their tray.

To update, run a newer installer, or on Mac drag the new app over the old one. Your settings are kept.

## Uninstall

Each uninstaller removes **everything** ClipSync put on the computer:

| | Mac | Windows | Ubuntu |
|---|---|---|---|
| How | Menu-bar icon → **Uninstall ClipSync…**, or **Uninstall ClipSync** from the DMG. The DMG one also cleans up if the app was already deleted. | **Settings → Apps → ClipSync → Uninstall**, **Start → ClipSync → Uninstall ClipSync**, or tray icon → **Uninstall ClipSync…** | Tray icon → **Uninstall ClipSync…** (asks for your password), or `sudo apt remove clipsync` |
| App | Moved to the Trash | Removed from the install folder | Package removed |
| Settings, secret, log | `~/Library/Application Support/clipsync` | `%AppData%\clipsync` | `~/.config/clipsync` |
| Received files | `~/Library/Caches/clipsync` | `%LocalAppData%\clipsync` | `~/.cache/clipsync` |
| Start at login | LaunchAgent | Registry Run entry | `~/.config/autostart/clipsync.desktop` |
| Other leftovers | Fyne's preferences and cache, macOS preferences file, saved window state | Fyne's preferences and cache, shortcuts, Apps entry, notification registration and settings | Fyne's preferences and cache |

ClipSync is stopped first. On Ubuntu, removing the package cleans these files from the home folder of **every** user on the machine. Each user's files are deleted with that user's own permissions.

Some things need admin rights to remove, so the uninstallers leave them:

- **Mac:** the macOS firewall entry and the notification permission, both in System Settings. They only exist if macOS asked.
- **Windows:** a firewall rule, which only exists if this PC ran ClipSync as the server.
- **Ubuntu:** nothing. If you opened port 7878 with `ufw`, close it yourself with `sudo ufw delete allow 7878/tcp`.

## Set up

Settings open on first launch. Later, open them from the tray or menu-bar icon → **Settings…**.

**On the remote machine (the VPS):**
1. Under **This computer**, choose **Server**.
2. Press **Generate** to make a secret, then **Copy**.
3. Click **Save**. The status shows *Listening on port 7878*.
4. Allow TCP port 7878 in the VPS's firewall or security group. macOS may also ask once whether to accept incoming connections.

**On your own computer:**
1. Choose **Client**.
2. Enter the VPS's IP address.
3. Paste the secret. Your remote desktop app's text sync carries it across.
4. Click **Save**. The status shows *Connected to …*.

Then copy something on either machine and paste it on the other. To take a screenshot to the clipboard on a Mac, press **⌃⇧⌘4**. Plain ⇧⌘4 saves a file instead. On Windows, press **Win+Shift+S**.

## Files and folders

Copy files or folders in Finder, Explorer or your Linux file manager, then paste them on the other computer. Both computers need ClipSync 1.2.0 or later.

- **Progress:** a transfer that takes more than a moment shows a small window at the bottom right of the screen, on both computers, with the speed, the time left and a **Cancel** button. It never takes the keyboard focus. Wait for **Ready to paste** before you paste.
- **The last copy wins:** copying something else, on either computer, stops a transfer that is still running.
- **Every file copy is sent,** because ClipSync can't know where you'll paste. If you don't want that, turn off **Sync copied files and folders** in Settings.
- **Size limit:** 1 GB per copy unless you change **Largest file copy**, on both computers.
- **Where received files are kept:** in a hidden folder, until you paste them. They are deleted after a day, or sooner if they take up more than 5 GB. The last copy stays while it is on the clipboard.
- **Not sent:** links (symbolic links, junctions) and special files. A Mac app copied as a file can lose parts that way, so zip it first.
- **Cut** is treated as copy: the originals stay where they are.
- **Names:** characters Windows doesn't allow, such as `:` or `?`, become `_` there.
- **Mac permission:** the first time you copy something from your Desktop, Documents or Downloads folder, macOS asks whether ClipSync may read it. Click **Allow**. To change it later, go to **System Settings → Privacy & Security → Files & Folders**.

## The icon

The tray / menu-bar icon shows whether clips can sync right now:

| Icon | Meaning |
|---|---|
| Green dot | **Syncing.** As client: connected to the server. As server: at least one client is connected. |
| Red dot | **Not syncing.** Not set up, still connecting, the other computer is off or unreachable, the secret is wrong, or the port is busy. The menu's first line says which. |
| No dot | Paused |

On the Mac, ClipSync appears only in the menu bar, not in the Dock or the app switcher (⌘Tab).

## The menu

| Item | What it does |
|---|---|
| *status line* | During a file transfer, *Sending Photos: 40%*. Otherwise shows *Connected to …*, *Listening · 1 client connected*, *Wrong secret*, and so on |
| Pause syncing | Stops syncing in both directions until you untick it |
| Settings… | Opens the settings window |
| Start at login | On Mac, a LaunchAgent (shown in System Settings → General → Login Items). On Windows, the current user's Run key (shown in Task Manager → Startup apps). Neither needs admin rights. |
| Open log | Opens the log file |
| Quit ClipSync | Stops ClipSync |

### Settings

| Setting | Default | |
|---|---|---|
| This computer | Client | **Server** on the remote machine, **Client** on yours |
| Server address | — | Client only: the server's IP or host name. `1.2.3.4:9000` also sets the port. |
| Port | 7878 | Server: the port to listen on. Client: the server's port. |
| Secret | — | Must be the same on both computers. Treat it like a password: anyone who has it can read and change your clipboard while ClipSync runs. |
| Largest clip | 50 MB | Bigger text and images are skipped |
| Sync copied files and folders | **on** | |
| Largest file copy | 1 GB | Bigger copies are not sent, and not accepted. Set it on both computers. |
| Start ClipSync when I log in | on | |
| Show a notification when a clip arrives | **off** | For example *"Image received: 2.3 MB from 203.0.113.5, ready to paste."* |

**Test connection** checks the settings without saving them:
- **As client:** it connects to the server and checks that both have the same secret. It tells you if the address can't be found, the server refused or didn't answer (firewall?), or the secret is wrong.
- **As server:** it checks that the port can be used, and lists this computer's addresses to enter on the client.

**Save** runs the same check first. If the check fails, ClipSync asks whether to save anyway, because the other computer may just be off.

Settings are saved to `~/Library/Application Support/clipsync/config.json` on Mac and `%AppData%\clipsync\config.json` on Windows. The log, `clipsync.log`, is in the same folder.

## Good to know

- **Leave your remote desktop app's clipboard sync on or turn it off.** Both work. ClipSync recognizes content that is already on the clipboard and doesn't write it again.
- **Passwords aren't synced** if the app that copied them marks them sensitive, as 1Password, Bitwarden and macOS Passwords do.
- **With a remote desktop app that also syncs text,** such as Jump Desktop: it can't sync files, but it sends their names or a `file:///C:/…` link across as text, which replaces the files on the clipboard. ClipSync recognizes that and puts the files back within a second. If you paste a name or link instead of the file, paste again, or turn off clipboard syncing in the remote desktop app.
- **On a Wayland desktop** apps can't choose where their windows go, so file progress is shown in the tray menu only.
- ClipSync must run in the logged-in desktop session, not over SSH or as a Windows service.
- Only one copy runs at a time. Opening it again just brings up Settings.
- The client reconnects on its own after a dropped connection. If port 7878 is busy, the server keeps trying until it's free.
- The server accepts several clients and relays clips between them.
- The Windows app needs OpenGL, which any normal PC has. It may not start inside a VM that has no graphics driver. Use the command-line tool there.
- **Ubuntu VPS:** open the firewall with `sudo ufw allow 7878/tcp` if you use `ufw`, plus your provider's firewall. ClipSync works with X11 sessions, which is what xrdp and VNC give you, and with Wayland desktops.
- **Ubuntu desktop without a tray:** plain GNOME on other distributions has no tray. Install the AppIndicator extension, or open Settings by running `clipsync` again.

## Command-line tool

`dist/cli/` has a version without a window, for debugging or headless use:

```sh
clipsync keygen                         # make a secret
clipsync set-secret                     # save one made elsewhere
clipsync serve [-listen :7878]          # server
clipsync connect -server HOST[:7878]    # client
```

Add `-v` to log what was skipped and why, `-files=false` to leave files out, and `-max-file-mb N` to change their size limit. If the app has been set up, the CLI uses the app's secret.

## Build

```sh
brew install mingw-w64 makensis   # Windows cross-compiler and installer builder, once
./build.sh                        # needs Docker running, for the Linux build
```

The script builds everything into `dist/` from a Mac. It needs Go 1.27+, Xcode command line tools, and Docker. The version comes from the `VERSION` file.

The Linux app and `.deb` are built in an Ubuntu 22.04 container (`installer/linux/Dockerfile`), so they run on Ubuntu 22.04 and later. The package's dependencies are computed from the binary. To test the real X11 clipboard path, `tools/linux-smoke.sh` runs a server and a client on two virtual displays and copies text, images, files and folders between them. The GUI uses [Fyne](https://fyne.io), which needs cgo, so the Windows app is cross-compiled with mingw-w64. The icons are drawn in `assets/*.svg`, and `build.sh` renders them with macOS's own SVG support (`tools/render-icons.swift`).

## How it works

Each side watches its clipboard. On a change, it reads the plain text and the image, as PNG, and sends both as one message. The receiver writes them to its clipboard together. The library [`golang.design/x/clipboard`](https://pkg.go.dev/golang.design/x/clipboard) converts between PNG and each platform's own image types: TIFF on macOS, bitmaps on Windows. That conversion is the step most remote desktop apps skip.

To prevent echoes, each side remembers a hash of what it last sent or received. It also remembers the hash of the same content as read back after writing it, because Windows re-encodes images. Content that matches either hash isn't sent again.

A file copy puts only the files' locations on the clipboard, so ClipSync sends the files themselves, as a tar stream cut into small pieces. Text and images copied meanwhile go in between. The receiver unpacks them into its hidden folder, checks that everything arrived, and only then puts them on the clipboard. File names from the other computer aren't trusted: paths that try to leave the folder are refused, and Go's `os.Root` enforces it.

The connection uses TLS 1.3. The server's certificate is generated at startup and isn't checked. Instead, each side proves it knows the secret with an HMAC over keying material exported from that TLS session. The value is unique to each session, so a man in the middle can't pass a proof from one session to another. The client proves itself first, so someone who connects without the secret learns nothing.

| File | |
|---|---|
| `node.go`, `conn.go` | Sync, the wire protocol, and authentication |
| `files.go`, `transfer.go` | Copied files: listing, packing and unpacking them, the hidden folder, and sending them |
| `progress.go`, `popup_*.go` | The progress window at the bottom right |
| `engine.go`, `config.go` | Runs sync for the saved settings and restarts it when they change |
| `gui.go`, `trayicon.go`, `dock_*.go` | Tray/menu-bar menu and status dot, settings window, notifications, keeping out of the Mac Dock |
| `testconn.go` | Settings → Test connection |
| `autostart_*.go` | Start at login (LaunchAgent, registry Run key, XDG autostart) |
| `instance.go` | Single instance |
| `uninstall_*.go`, `installer/` | Windows installer (NSIS), Mac uninstaller script and app, Linux `.deb` with build image and removal scripts |
| `board_system.go` | The OS clipboard |

## Development

```sh
go test -race ./...              # everything, including the settings window
go test -race -tags nogui ./...  # without the GUI (no cgo)
```

The tests run real client and server nodes over loopback TLS against an in-memory clipboard. They cover sync in both directions, no echo, pausing, restarting with new settings, a wrong secret, and a busy port. For files they add unsafe names, size limits, cancelling, a connection lost halfway, and passing files on to other clients. The settings window is tested off-screen with Fyne's test driver. To see what it renders, set `CLIPSYNC_SHOTS=/some/dir`.
