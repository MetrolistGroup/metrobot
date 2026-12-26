# Scrobbling setup reference

Checked against the v14.2.0 source. Open the account picture > Integrations > the service.

- Last.fm: Connect your Last.fm account > enter username and password in the app > Connect. Logged in as shows the account.
- ListenBrainz: Connect with a ListenBrainz user token. Copy your own token from https://listenbrainz.org/settings/ into the app only.
- Sonosphere: create a token on Sonosphere under Settings, Applications.
- teal.fm: Connect your Atmosphere account with your handle and an app password.

Each service has its own switch to submit plays. Now Playing updates is separate: it shows the current song and is not a scrobble.

When a play counts: by default the song must be at least 30 seconds long and play for half its length or 180 seconds, whichever comes first. So a 40-second song counts after 20 seconds. The page has Minimum song duration, Scrobble delay and Max delay.

Not appearing:
1. Check that the account is connected and its switch is on.
2. Play a new song past the point above, then look at the history on the service, not at Now Playing.
3. If Last.fm says to sign in again, do that. The app keeps those plays and sends them after you sign in.
Plays while offline are sent later. Pause listening history in Settings > Privacy also matters: the app does not record plays while it is on. On iOS, plays while casting are not scrobbled.

Do not suggest disconnecting as a fix, because plays that wait to be sent can be lost. If it still fails, ask for the service, platform, app version and error text. Nobody should post a password or token.
