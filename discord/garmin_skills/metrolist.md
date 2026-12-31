# Metrolist project reference

Metrolist is a free YouTube Music app for Android, iOS, Windows, macOS and Linux. It is open source under GPL-3.0 in one public repository: https://github.com/MetrolistGroup/Metrolist. Version 14 came out on 14 November 2026. It replaced the Android-only 13.x app and was called the KMP rewrite before release. The last 13.x release is 13.7.0 from 7 September 2026, and 13.x gets no more fixes. Someone on 13.x should make a backup in the app, then install v14 over it. Nobody can promise that this fixes their problem. Everyone can download it: there is no donor, tester or source access gate. Facts here were checked on 26 December 2026 against v14.2.0. Use live tools for the current version and for what a release changed.

Mostafa Alagamy created Metrolist. Lamp started the desktop version. Nyx is the lead developer now. Nyx and Lamp made Metrobot. Other people contribute too, so check GitHub before you say who did something.

The app plays YouTube Music with or without signing in, without ads. Signing in with Google works on every platform, also worked in 13.x, and adds the account library, likes and playlists. Explicit songs can need sign-in.

Links: website https://metrolist.cc, FAQ https://metrolist.cc/#faq, Discord https://dsc.gg/metrolist, Telegram https://t.me/metrolistapp, stable downloads https://github.com/MetrolistGroup/Metrolist/releases/latest, bug reports https://github.com/MetrolistGroup/Metrolist/issues/new

Official nightlies include Android APK, iOS IPA, Linux x64 AppImage, macOS arm64 DMG and Windows x64 ZIP. Check `get_metrolist_changes(ref=nightly)` for current files and links, including the optional Windows installer. Never call a download unofficial just because it is missing from the current list.

## On-demand platform and feature details

Requirements and stable files:
- Android 7 or newer: https://github.com/MetrolistGroup/Metrolist/releases/latest/download/Metrolist.apk. One APK for every phone, TV and Android Auto, with casting built in. The app ID is `com.metrolist.music`, so it updates 13.x in place. Back up first and do not uninstall or clear data. The old FOSS and Google Cast versions merged into this APK. IzzyOnDroid has the same app without the in-app updater: https://apt.izzysoft.de/fdroid/index/apk/com.metrolist.music. Obtainium works too.
- iOS or iPadOS 17 or newer: https://github.com/MetrolistGroup/Metrolist/releases/latest/download/Metrolist.ipa, installed with SideStore, AltStore, Sideloadly or TrollStore. Source for SideStore and AltStore: https://github.com/MetrolistGroup/Metrolist/releases/latest/download/metrolist-altstore.json. It is not on the App Store and cannot update itself.
- Windows 10 or newer: x64 or ARM64, as an installer or a portable zip. The x64 zip is https://github.com/MetrolistGroup/Metrolist/releases/latest/download/Metrolist-Desktop-windows.zip.
- macOS 15 or newer: Apple silicon or Intel DMG. The app is unsigned, so macOS asks before the first start. Homebrew: `brew install --cask metrolistgroup/tap/metrolist`.
- Linux: x64 or ARM64 AppImage. Community packages: AUR `metrolist-desktop-bin`, a Nix flake and a Flatpak on https://flatpark.org/apps/com.metrolist.desktop/. The project itself does not release MSI, DEB, RPM or Flatpak files.
Check the stable release for versioned filenames and `SHA256SUMS`.

GitHub schedules a [nightly](https://github.com/MetrolistGroup/Metrolist/releases/tag/nightly) daily when main changes. Maintainers can also start one manually. The Linux .zsync file is update metadata. Download the AppImage to run the app. Sign the IPA for your device before installing. Nightly installs over stable. Say that it may be unstable, never promise that it fixes something, and do not ask for a backup first.

Features: Discord Rich Presence; Last.fm, ListenBrainz, Sonosphere and teal.fm scrobbling; Listen Together; casting to Google Cast, FCast, Sonos and DLNA; Device Connect; Android Auto; widgets; equalizer and crossfade; lyrics with translation and romanization; song recognition; music videos; animated covers; Wrapped recaps; imports from other music apps and services; filters for explicit, AI-made and short songs; themes and player layouts.

Install steps for each platform: https://github.com/MetrolistGroup/Metrolist/tree/main/docs/install
