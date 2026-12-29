# Grabtide

A download manager for Windows with a Chrome extension that hands browser downloads to it.
The name and contact address live in `internal/brand/brand.json`; change it there and run `build.sh`.

## Screenshots

Version 1.2.0, taken on a test machine running Linux, so folder names look different on Windows. The film on the test page is Big Buck Bunny, (c) Blender Foundation, [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/).

A download button appears on a playing video:

![Download video button on a playing video](docs/screenshots/1-video-button.png)

Choose the name, category and folder:

![Download window](docs/screenshots/2-download-window.png)

The file arrives over several connections at once, and can be paused:

![Download in progress with eight connections](docs/screenshots/3-progress.png)

![Download complete](docs/screenshots/4-complete.png)

The main window lists every download:

![Main window with three downloads](docs/screenshots/5-main-window.png)

## Install

1. Run `Grabtide-Setup-1.2.1.exe`. It installs for your user only and needs no administrator rights, unless you choose a folder such as Program Files. Run a newer version over the old one to update; Chrome can stay open. The file is not code signed, so Windows SmartScreen may ask you to confirm with More info, Run anyway.
2. In the app choose Set up browser and follow the steps: open `chrome://extensions`, turn on Developer mode, choose Load unpacked, and pick the `extension` folder inside the install folder. Edge and Brave work the same way.

Chrome does not let an installer add an extension that is not in the Chrome Web Store, which is why step 2 is done by hand.

## What it does

* Splits a file over up to 32 connections and keeps splitting the largest remaining part as connections become free. Adapts when a server allows fewer.
* Pause, resume, recovery after a crash or lost connection, and new addresses for expired links.
* Takes over browser downloads by file type, with cookies, referrer and file name. If the app cannot take one, the browser keeps it. Hold Alt while clicking to keep one in the browser.
* A download button on playing videos that the page loads as a plain file or as an open HLS stream, also inside embedded players and in full screen. No button appears when there is nothing the app can fetch.
* Download all links on a page, numbered series such as `photo[001-120].jpg`, and optional clipboard watching.
* Categories with folders, several queues, a scheduler with sleep and shut down, speed limits, proxy, site logins, FTP.

## What it does not do

* It does not download video from YouTube, and shows no video button there.
* It does not unlock encrypted streams or copy protected (DRM) video. These are refused.
* Live streams, and videos that a site only sends in separate pieces without an HLS playlist.
* When an HLS video keeps its sound in a separate stream, the sound is saved as a second file, unless the FFmpeg program is already on the computer to join them.
* Downloads that a site only gives in answer to a form (POST), and downloads in incognito windows. Those stay in the browser.
* Crawling a whole site, automatic updates, and antivirus integration.

## Videos and your responsibility

Many sites do not allow downloads in their terms unless they offer them themselves. Download only what you own or have permission to keep.

## Privacy

Everything stays on the computer. The list and settings are in `%LOCALAPPDATA%\Grabtide`. Cookies and passwords are encrypted for your Windows account, and cookies are removed when a download finishes. The app listens only on 127.0.0.1 and every call needs a secret that changes at each start.

## Source layout

| Folder | Contents |
| --- | --- |
| `cmd/app` | The app: tray icon, windows, start and stop |
| `cmd/host` | Link program that Chrome starts to reach the app |
| `internal/engine` | Downloads, queues, scheduler, HLS, storage, with tests |
| `internal/api` | Private address used by the interface and the extension |
| `internal/platform` | Windows specific code |
| `internal/ui/web` | The interface |
| `extension` | The Chrome extension. Use the built copy in `dist/app/extension`, which has its manifest filled in |
| `installer`, `tools`, `build.sh` | Packaging |
| `tests` | Tests with a real Chromium, the extension and the app |

## Build and test

`./build.sh` on Linux or WSL with Go, Python 3, makensis and go-winres. `go test -race ./...` runs the engine tests.

## Contact

Questions or problems: [manoke@hotmail.co.za](mailto:manoke@hotmail.co.za)
