# Discord Rich Presence (RPC) setup reference

Checked against the v14.2.0 source. No Google login needed.

Setup: open the account picture > Integrations > Discord > Log in, allow it on the Discord page, then turn on Discord Rich Presence and play a song. Integrations is next to Settings in the account menu, not inside Settings. On desktop the Discord page opens in the browser and returns to the app. If nothing happens, use Open again in the waiting window.

Not showing:
1. The page must say Logged in and Discord Rich Presence must be on.
2. Discord hides activity while the status is Invisible. Use Online, Idle or Do Not Disturb.
3. In Discord, activity sharing must be allowed for your account and that server (Discord settings > Activity Privacy).
4. Refresh RPC on the same page sends the activity again.

Metrolist can send an Online status, which may override Invisible or Do Not Disturb, also after playback stops.

Discord hides your own profile buttons from you. Ask a friend to look. Advanced mode changes the activity type, name, texts and the two buttons.

Turning the switch off stops sharing but keeps the login. Log out removes it after a confirmation.

Never ask for a Discord token and never suggest desktop IPC tools.
