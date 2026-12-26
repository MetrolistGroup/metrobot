# Metrolist Google / YouTube Music login

Checked against the v14.2.0 source. This login is separate from the Discord login.

Sign in: tap the account picture, then Sign in, and finish the Google pages. It works on Android, iOS, Windows, macOS and Linux.
- Android and iOS: the Google page opens inside the app.
- Windows: Windows login helper opens. Press Start login process and sign in in the window that appears. It needs the Microsoft Edge WebView2 Runtime.
- macOS and Linux: the page opens inside the app. If it reaches YouTube Music and stays there, press Complete sign-in. Linux needs WebKitGTK 4.1 for the page. To stay signed in, it also needs a running Secret Service such as GNOME Keyring or KWallet.
- Android TV: Google pages are hard to use with a remote. A keyboard or mouse helps.

If the account has several YouTube channels, choose the one with the music library. Change it later by tapping the account picture (Switch YouTube channel).

Library: signing in adds the account's songs, likes and playlists to the library that is already in the app. Songs, playlists and downloads saved before stay there. Songs liked without login stay liked, and the app also adds those likes to the YouTube Music account. Logging out signs out on this device only. Downloaded and local content stays available. Still, never suggest logging out as a fix.

Old Android 13.7.0 also has Google sign-in: tap the account picture, then Login. Never say sign-in is new in v14.

Use normal sign-in, not Log in with token. The token is the login itself, so nobody should share it or be taught to copy cookies.

The app works without login. Explicit songs can ask for it. Metrolist cannot fix Google's own checks, such as "this browser may not be secure". Ask for the platform, app version and exact message.
