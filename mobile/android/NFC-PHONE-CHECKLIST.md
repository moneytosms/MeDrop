# NFC tap-to-send phone test checklist

The hosted emulator has no NFC hardware, so run these checks on two physical NFC phones and one writable blank NTAG213/215/216 sticker.

1. **No NFC hardware / NFC off**
   - On a phone without NFC: confirm no NFC line appears on Home and no "Set up a tap sticker" row appears on a paired computer's page.
   - On an NFC phone with NFC turned off: confirm Home shows `"NFC is off. Turn on"`, tapping it opens Android NFC settings, and returning after enabling NFC clears the line.

2. **Unpaired phone-to-phone tap**
   - Open MeDrop Home on both unlocked phones with Receiving on.
   - Hold backs together for 1–2 seconds until haptic tick + expanding ring appear.
   - Confirm a card with the other phone's name comes out of the light on both, with **Connect** and no digits.
   - Tap **Connect** on one: it waits for the other. Tap it there: both show "Connected".
   - Repeat with two other phones and tap **Not now** on one: the other says "Not connected".

3. **Paired phone-to-phone tap (connect & send)**
   - With nothing chosen on either phone: tap backs together; confirm both show "Connected" with **Choose files**.
   - Share a photo/file to MeDrop on phone A (held banner visible), hold backs together with phone B (unlocked on Home): confirm the file sends immediately over the network to phone B without tapping a card.

4. **Lock / wrong-screen gating**
   - Lock phone B (or leave it on Settings / Device page / another app) and tap with phone A: confirm phone B does not answer.
   - Pull the phones apart halfway through contact: confirm neither phone shows a broken state and a second tap succeeds.

5. **Computer tap sticker**
   - On a paired computer's page, tap "Set up a tap sticker" and touch a blank sticker. Confirm "Sticker ready" appears.
   - Tap the same sticker later with nothing chosen: confirm MeDrop opens straight to that computer's page.
   - Share a file to MeDrop, then tap the sticker: confirm the file sends immediately to that computer.
   - Touch a sticker that already contains a URL or another app's data during setup: confirm MeDrop asks `"Replace sticker?"` before overwriting, and Cancel leaves the existing content intact.
   - Test a sticker written by a different phone (unknown random ID): confirm MeDrop ignores it and grants no trust.

6. **Reduced motion**
   - Turn on "Remove animations" in Android Accessibility settings (animator duration scale 0), then tap: confirm the haptic tick still fires and no expanding ring animates.

7. **Phone without MeDrop** (another Android, then an iPhone)
   - With phone A on Home and nothing picked, touch phone B: A buzzes and says to tap the banner. On B the banner opens A's page, not the website, and A shows "iPhone connected" with **Choose files**.
   - Choose a file on A, download it on B: A shows progress, then **Sent**. B says "All done".
   - Tap **Done** on A: A is back on Home (or in Gallery, if shared from there). B still says "All done".
   - Touch again: B opens a new page that loads. It never says it cannot reach the other device.
   - Share a web link to MeDrop on A, touch B: B opens that link.
   - Turn Wi-Fi off on A, touch B: B opens the MeDrop website.

8. **MeDrop closed on one phone** (both on 1.9.0 or later)
   - Close MeDrop on phone B, keep it unlocked, open MeDrop on A and touch: MeDrop opens on B and the two connect, at the latest on a second touch.
   - Repeat with a file picked on A: it is sent.
   - Note the phone model and Android version if B only vibrates.

9. **No network between the phones** (both on this version, Android 10 or later)
   - Turn Wi-Fi on but join no network on both phones, then touch: both pair, or show "Connected" if they were paired. Send a photo.
   - The same with **Add** on A and **Scan its code** on B. Note the seconds from scan to digits.
   - The same on a college or guest Wi-Fi, then with Tailscale on.
   - Note how far away and how quickly the code is recognized.
   - On A choose **A phone without MeDrop**, **No Wi-Fi**. With an iPhone scan the first code, join, scan the second, and download a photo.

10. **Touch spot and animation**
   - **Settings**, **Where to touch phones**: note whether the spot is where your phone's NFC is, and whether it is upside down. Drag it, leave and return: it stays.
   - Touch two phones: a wave bends the screen from that spot on both.
