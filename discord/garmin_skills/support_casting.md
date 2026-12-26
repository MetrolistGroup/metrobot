# Casting support reference

Checked against the v14.2.0 source.

Metrolist casts to Google Cast (Chromecast, Google TV), FCast, Sonos and DLNA devices from Android, iOS, Windows, macOS and Linux. Bluetooth speakers and AirPlay use the system's own audio output. The normal Android APK has casting built in.

How: be on the same Wi-Fi as the device, play a song, open the cast button in the player and pick the device. Cast settings are in Settings > Player and audio > Cast. If a DLNA device is not listed, use Add device by URL with its device description address.

Problems:
- No devices: check the same Wi-Fi, allow local network access for Metrolist, then close and reopen the device picker. Guest Wi-Fi and VPNs often keep devices apart.
- "The speaker has not requested the audio stream": the firewall blocks it. Allow Metrolist through the firewall on that computer.
- "Leave Listen Together before casting": casting does not work inside a room.
- iOS: keep Metrolist open while casting.
- Casting was broken before v14.2.0 for Google Cast, DLNA and Sonos. That release fixed it, so check the app version first.

If it still fails, ask which device it is, and whether finding it, connecting or playing fails.
