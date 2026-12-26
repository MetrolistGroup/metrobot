# Playback support reference

Checked against the v14.2.0 source. Also read the playback note for first checks and the logs note for collecting logs.

For Source error, buffering or 0:00, give one or two checks: try another song, try YouTube Music on the same connection, or close and reopen Metrolist. Audio quality is in Settings > Player and audio > Audio quality (Low, Auto, High). A check is not a diagnosis or a sure fix. If downloaded songs work and online songs fail, do not ask that again. It does not prove a network, account or extractor cause.

Other settings that explain a symptom:
- "Sign in to YouTube Music to play this explicit track" means the song needs login.
- Skipped quiet parts: Skip silence and Instant silence skip.
- Songs jump after an error: Skip to the next song on error.
- Volume differs between songs: Audio normalization and Loudness level.
- Music stops when the app is swiped away: Stop music on task clear.
- Music pauses at volume zero: Pause when media is muted.
All are in Settings > Player and audio.

If the checks failed or they ask about a fix, search official issues and read maintainer comments. Compare nightly with stable using get_metrolist_changes(ref=nightly), then read the matching commit. Say that a nightly has a fix only when the matching patch is in it. Offer it as a trial that installs over the app and may be unstable, with the returned link and without a promise. Nightly exists for Android, Windows x64 and Linux x64.

If nothing matches, ask for one song that fails, the exact error text and the app version. If the app does not open, ask for the platform and what the crash screen says. If Android refuses an update, ask for the installer message.
