<p align="center"><img src="docs/icon.png" width="128" alt=""></p>

<h1 align="center">Sanctuary</h1>

<p align="center">Your iPhone, as your own private streaming service.<br>
Movies and music stay on the phone. Watch them from any web browser, anywhere.</p>

<p align="center"><a href="https://github.com/jakebway/Sanctuary/releases/latest"><b>Download the newest build</b></a></p>

## Set up

1. Download `Sanctuary.ipa` from [Releases](https://github.com/jakebway/Sanctuary/releases/latest) and install it with FlareStore.
2. Open Sanctuary and tap **Media +** to add a movie or song. You can also drop files into **On My iPhone, Sanctuary** in the Files app. Tap a cover to watch it right on the phone.
3. Tap **Turn on** and follow the two short steps. The first signs you in to Tailscale, a free service that gives the phone its web address.
4. Open that address on any other device and type the password shown in the app.

## On a Fire TV

1. On the TV, install **Downloader** (by AFTVnews) from the Appstore.
2. Let it install apps: **Settings, My Fire TV, Developer options, Install unknown apps, Downloader**. If there are no Developer options, open **About** and press the TV's name seven times.
3. In Downloader, enter `github.com/jakebway/sanctuary/raw/tv/tv.apk` and press **Go**, then **Install**. That address always has the newest build.
4. Open Sanctuary and type the address and password from the iPhone app, once.

Like the website, it works from anywhere as long as Sanctuary is on. It offers new versions by itself with an **Update** button at the top.

## How it works

| Problem | What Sanctuary does |
| --- | --- |
| iPhones can't normally be reached from the internet | Tailscale is built into the app. Its Funnel feature gives the phone a public HTTPS address, with no separate app or router settings. |
| iOS pauses apps in the background | It plays silence to stay awake and restarts it when calls or headphones stop it. Optional low-power location adds a second layer. |
| Connections die when the phone changes networks or gets paused | It notices, rebuilds the connection, and logs every gap under **Settings** (the gear). |
| Browsers refuse MKV files and Dolby sound | The browser watching the video repackages it on the fly. The phone only sends the file. |
| Apple's player refuses MKV, AVI, WMV, WebM, DTS and more | The app reads them with FFmpeg and feeds Apple's player short MP4 pieces while you watch. What it can play stays untouched; the rest is converted by the iPhone's video chip. |
| A phone's upload is slow | The website downloads over five connections at once and loads as much ahead as it can, so it keeps playing when the signal drops. The app also makes a lighter version of each MP4 or MOV by itself: the same picture size in HEVC, usually about half the data. It takes the original's place once every browser you use can play it. See [docs/speed.md](docs/speed.md). |
| Captions come in many forms | It reads them from inside MKV and MP4 files, from files next to the movie, or from files you add on the website. It can also find them online by itself, or let you browse them. They're saved in the **Captions** folder in the Files app, and every device shows the same ones. Only the title and a fingerprint of the file are sent. |
| Some big videos have no table of contents, so browsers search the whole file first | The phone makes one, which takes a moment because the file is right there. |
| Captions are often out of sync | It quietly listens for when people talk and lines the captions up with the voices, on the phone. This can't hear DTS or TrueHD sound. |
| The address is public | Nothing shows without the password. Guessing is limited, and changing the password signs everyone out. |

## What's where

- `Sanctuary/`: the iPhone app (SwiftUI)
- `Engine/`: the web server and Tailscale connection (Go). `Engine/media/web` is the website.
- `TV/`: the Fire TV app (Kotlin). GitHub Actions builds it and adds it to the release.
- `Web/`: source of the video repackager. Run `npm install && npm run build` after changing it.
- `Engine/reel`: plays what Apple's player can't open. `Scripts/build-reel.sh` builds the parts of [FFmpeg](https://ffmpeg.org) 8.0 that it uses, unchanged and under the LGPL 2.1.
- `Scripts/build-engine.sh`: builds the server for iPhone on Linux. GitHub does this by itself and keeps the result on the `engine` branch.
- `Scripts/make_tv_art.py`: the TV app's icon and banner
- `Scripts/build-ipa.sh`: builds the unsigned IPA on a Mac. GitHub Actions runs it on every push. iOXcode can build the app on an iPhone instead.

To try the website on a computer: `cd Engine && go run ./cmd/dev FOLDER PASSWORD`

## Thanks to

[Tailscale](https://github.com/tailscale/tailscale) (BSD-3-Clause), [Mediabunny](https://github.com/Vanilagy/mediabunny) (MPL-2.0),
[OpenSubtitles](https://www.opensubtitles.com) captions and title lookup through [Stremio](https://www.stremio.com)'s public add-ons,
[ffsubsync](https://github.com/smacke/ffsubsync) (MIT) for its way of syncing captions,
the [Bricolage Grotesque](https://github.com/ateliertriay/bricolage) and [Figtree](https://github.com/erikdkennedy/figtree) fonts (OFL),
and [nothering](https://github.com/devxoul/nothering) (MIT) for its approach to staying alive in the background.
