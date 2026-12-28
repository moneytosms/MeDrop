package dev.deviceshare.android

import android.app.Activity
import android.app.KeyguardManager
import android.app.PendingIntent
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.nfc.NdefMessage
import android.nfc.NdefRecord
import android.nfc.NfcAdapter
import android.nfc.Tag
import android.nfc.cardemulation.CardEmulation
import android.nfc.tech.IsoDep
import android.nfc.tech.Ndef
import android.nfc.tech.NdefFormatable
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import java.io.ByteArrayOutputStream
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

internal sealed class NfcAvailability {
    data object Unavailable : NfcAvailability()
    data object Disabled : NfcAvailability()
    data object Enabled : NfcAvailability()
}

internal sealed class NfcStickerWriteOutcome {
    data class Written(val stickerId: String) : NfcStickerWriteOutcome()
    data object NeedsOverwriteConfirm : NfcStickerWriteOutcome()
    data class Error(val message: String) : NfcStickerWriteOutcome()
}

internal object NfcTapController {
    private val mainHandler = Handler(Looper.getMainLooper())
    private val ioExecutor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "medrop-nfc").apply { isDaemon = true }
    }
    private val linkExecutor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "medrop-tap-link").apply { isDaemon = true }
    }
    private val touches = AtomicInteger()
    private val hceSession = NfcHceSession()
    private val replayCache = NfcReplayCache()

    @Volatile
    private var appUnlockedAndHome = false

    @Volatile
    private var currentRoleIsHce = false

    @Volatile
    private var ownFingerprintProvider: () -> String = { "" }

    @Volatile
    private var outgoingPayloadProvider: () -> ByteArray? = { null }

    @Volatile
    private var onPeerTapped: ((NfcTapProtocol.TapPayload) -> Unit)? = null

    @Volatile
    private var onStickerTapped: ((String) -> Unit)? = null

    @Volatile
    private var onTapFeedback: ((String?) -> Unit)? = null

    /** Asked off the main thread at every touch, so it is never an old page. */
    @Volatile
    private var tapLinkProvider: () -> String? = { null }

    @Volatile
    private var onLinkRead: (() -> Unit)? = null

    /** Whether MeDrop's own screen is in front. */
    @Volatile
    var isAppOpen = false
        private set

    @Volatile
    private var onLinkTapped: ((String) -> Unit)? = null

    private var activeActivity: Activity? = null

    // What the screen last asked for, to put back after a pause.
    private var wantedEligible = false
    private var wantedOffering = false
    private var dispatchedTag: Tag? = null
    private var dispatchedLink: String? = null
    private var dispatchedAt = 0L

    // Holding something to send: while this phone is the card it does nothing else.
    @Volatile
    private var offering = false
    private var listenOnly = false
    private var stickerWriteTarget: String? = null
    private var stickerWriteAllowOverwrite = false
    private var stickerWriteCallback: ((NfcStickerWriteOutcome) -> Unit)? = null
    private val readerActive = AtomicBoolean(false)

    private val roleSwapper = NfcRoleSwapper { role ->
        mainHandler.post { applyRole(role) }
    }

    private val tickRunnable = object : Runnable {
        override fun run() {
            val nextDelay = roleSwapper.onTick(System.currentTimeMillis()) ?: return
            mainHandler.postDelayed(this, nextDelay)
        }
    }

    fun availability(context: Context): NfcAvailability {
        val adapter = runCatching { NfcAdapter.getDefaultAdapter(context) }.getOrNull()
            ?: return NfcAvailability.Unavailable
        return if (runCatching { adapter.isEnabled }.getOrDefault(false)) {
            NfcAvailability.Enabled
        } else {
            NfcAvailability.Disabled
        }
    }

    fun openNfcSettings(context: Context) {
        val primary = Intent(Settings.ACTION_NFC_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val fallback = Intent(Settings.ACTION_WIRELESS_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        runCatching { context.startActivity(primary) }
            .onFailure { runCatching { context.startActivity(fallback) } }
    }

    fun isHceServingAllowed(): Boolean = appUnlockedAndHome && currentRoleIsHce

    fun onHceApduActivity() {
        roleSwapper.holdForExchange(System.currentTimeMillis(), 3_000L)
    }

    fun onHceDeactivated() {
        touches.incrementAndGet()
        hceSession.reset()
        roleSwapper.releaseExchange()
    }

    /** Answers the first message of a phone reading this one as a tag. */
    fun answerTagSelect(raw: ByteArray?, respond: (ByteArray) -> Unit) {
        val touch = touches.get()
        linkExecutor.execute {
            val link = runCatching { tapLinkProvider() }.getOrNull()
            // The phones may have parted, or begun again, in the meantime.
            if (touch != touches.get()) return@execute
            respond(handleIncomingApdu(raw, isHceServingAllowed(), link))
        }
    }

    fun handleIncomingApdu(raw: ByteArray?, activeAndUnlocked: Boolean, link: String? = null): ByteArray =
        hceSession.handleApdu(
            raw = raw,
            isActiveAndUnlocked = activeAndUnlocked,
            ownFingerprint = ownFingerprintProvider(),
            outgoingPayloadProvider = outgoingPayloadProvider,
            tapLink = { link },
            onLinkRead = { mainHandler.post { onLinkRead?.invoke() } },
            onPeerPayload = { payload ->
                roleSwapper.releaseExchange()
                mainHandler.post {
                    onTapFeedback?.invoke(null)
                    onPeerTapped?.invoke(payload)
                }
            },
            onRejected = { _, detail ->
                roleSwapper.releaseExchange()
                mainHandler.post { onTapFeedback?.invoke(detail) }
            },
        )

    fun configureSession(
        ownFingerprint: () -> String,
        outgoingPayload: () -> ByteArray?,
        onPeer: (NfcTapProtocol.TapPayload) -> Unit,
        onSticker: (String) -> Unit,
        onFeedback: (String?) -> Unit,
        tapLink: () -> String?,
        onLink: (String) -> Unit,
        linkRead: () -> Unit,
    ) {
        onLinkRead = linkRead
        tapLinkProvider = tapLink
        onLinkTapped = onLink
        ownFingerprintProvider = ownFingerprint
        outgoingPayloadProvider = outgoingPayload
        onPeerTapped = onPeer
        onStickerTapped = onSticker
        onTapFeedback = onFeedback
    }

    fun setForegroundEligible(activity: Activity, eligibleOnHome: Boolean, offer: Boolean) {
        wantedEligible = eligibleOnHome
        wantedOffering = offer
        offering = offer
        activeActivity = activity
        val adapter = runCatching { NfcAdapter.getDefaultAdapter(activity) }.getOrNull()
        val keyguard = activity.getSystemService(KeyguardManager::class.java)
        val power = activity.getSystemService(PowerManager::class.java)
        val unlocked = (keyguard == null || !keyguard.isKeyguardLocked) &&
            (power == null || power.isInteractive)
        val enabled = adapter != null && runCatching { adapter.isEnabled }.getOrDefault(false)
        val canTap = eligibleOnHome && unlocked && enabled && stickerWriteTarget == null

        appUnlockedAndHome = canTap

        val cardEmulation = if (adapter != null) {
            runCatching { CardEmulation.getInstance(adapter) }.getOrNull()
        } else null

        if (canTap) {
            // While this phone is the card, Android still reads other tags, and
            // another MeDrop phone is one with a link. Take those here instead
            // of letting the browser open over the app.
            runCatching {
                val self = Intent(activity, activity.javaClass).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
                val flags = PendingIntent.FLAG_UPDATE_CURRENT or
                    (if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0)
                adapter?.enableForegroundDispatch(activity, PendingIntent.getActivity(activity, 0, self, flags), null, null)
            }
            runCatching {
                cardEmulation?.setPreferredService(activity, ComponentName(activity, NfcTapService::class.java))
            }
            if (!roleSwapper.isRunning) {
                val delay = roleSwapper.start(System.currentTimeMillis())
                mainHandler.removeCallbacks(tickRunnable)
                mainHandler.postDelayed(tickRunnable, delay)
            } else if (currentRoleIsHce) {
                setListenOnly(activity, adapter, listenOnlyWanted(activity))
            }
            readDispatchedTag()
        } else {
            mainHandler.removeCallbacks(tickRunnable)
            roleSwapper.stop()
            hceSession.reset()
            currentRoleIsHce = false
            setListenOnly(activity, adapter, false)
            runCatching { cardEmulation?.unsetPreferredService(activity) }
            runCatching { adapter?.disableForegroundDispatch(activity) }
            if (stickerWriteTarget == null) {
                disableReader(activity, adapter)
            }
        }
    }

    fun startStickerWrite(
        activity: Activity,
        targetFingerprint: String,
        allowOverwrite: Boolean,
        callback: (NfcStickerWriteOutcome) -> Unit,
    ) {
        val adapter = runCatching { NfcAdapter.getDefaultAdapter(activity) }.getOrNull()
        if (adapter == null || !runCatching { adapter.isEnabled }.getOrDefault(false)) {
            callback(NfcStickerWriteOutcome.Error("Turn on NFC first"))
            return
        }
        activeActivity = activity
        stickerWriteTarget = targetFingerprint
        stickerWriteAllowOverwrite = allowOverwrite
        stickerWriteCallback = callback
        appUnlockedAndHome = false
        currentRoleIsHce = false
        mainHandler.removeCallbacks(tickRunnable)
        roleSwapper.stop()
        hceSession.reset()
        enableReader(activity, adapter, forStickerWrite = true)
    }

    fun stopStickerWrite(activity: Activity) {
        stickerWriteTarget = null
        stickerWriteAllowOverwrite = false
        stickerWriteCallback = null
        val adapter = runCatching { NfcAdapter.getDefaultAdapter(activity) }.getOrNull()
        disableReader(activity, adapter)
    }

    fun onActivityPaused(activity: Activity) {
        isAppOpen = false
        mainHandler.removeCallbacks(tickRunnable)
        roleSwapper.stop()
        hceSession.reset()
        appUnlockedAndHome = false
        currentRoleIsHce = false
        stickerWriteTarget = null
        stickerWriteAllowOverwrite = false
        stickerWriteCallback = null
        val adapter = runCatching { NfcAdapter.getDefaultAdapter(activity) }.getOrNull()
        runCatching { CardEmulation.getInstance(adapter)?.unsetPreferredService(activity) }
        runCatching { adapter?.disableForegroundDispatch(activity) }
        setListenOnly(activity, adapter, false)
        disableReader(activity, adapter)
        if (activeActivity === activity) activeActivity = null
    }

    /**
     * Android delivers a tag to an open app by pausing and resuming it at once,
     * too fast for the screen to notice, so what it asked for is put back here.
     */
    fun onActivityResumed(activity: Activity) {
        isAppOpen = true
        if (wantedEligible) setForegroundEligible(activity, true, wantedOffering)
    }

    /** Runs once the screen takes taps, which is a moment later when the tap opened the app. */
    private fun readDispatchedTag() {
        val tag = dispatchedTag ?: return
        val link = dispatchedLink
        dispatchedTag = null
        dispatchedLink = null
        if (System.currentTimeMillis() - dispatchedAt > 10_000L) return
        roleSwapper.holdForExchange(System.currentTimeMillis(), 6_000L)
        ioExecutor.execute {
            try {
                // An app that was just opened needs a moment before it has a card to give.
                val giveUp = System.currentTimeMillis() + 4_000L
                while (outgoingPayloadProvider() == null && System.currentTimeMillis() < giveUp) Thread.sleep(150)
                when (tryIsoDepExchange(tag, quiet = link != null)) {
                    Exchange.DONE -> Unit
                    // The files are still on the page the tag named.
                    Exchange.FAILED -> if (link != null) mainHandler.post { onLinkTapped?.invoke(link) }
                    Exchange.NOT_MEDROP -> tryReadSticker(tag)
                }
            } finally {
                roleSwapper.releaseExchange()
            }
        }
    }

    /**
     * A tag Android handed to the open app: another MeDrop phone, perhaps. The
     * app is paused at this moment, so it is read once it has resumed.
     */
    fun onDispatchedTag(tag: Tag, link: String?) {
        dispatchedTag = tag
        dispatchedLink = link?.takeIf(NfcNdefTag::isWebLink)
        dispatchedAt = System.currentTimeMillis()
    }

    // A saved sticker still has to be read, so only without one stop polling.
    private fun listenOnlyWanted(activity: Activity) = offering && !NfcTapStore.hasAnySticker(activity)

    private fun setListenOnly(activity: Activity, adapter: NfcAdapter?, on: Boolean) {
        if (Build.VERSION.SDK_INT < 35 || adapter == null || on == listenOnly) return
        runCatching {
            if (on) {
                adapter.setDiscoveryTechnology(activity, NfcAdapter.FLAG_READER_DISABLE, NfcAdapter.FLAG_LISTEN_KEEP)
            } else {
                adapter.resetDiscoveryTechnology(activity)
            }
            listenOnly = on
        }
    }

    fun extractStickerIdFromIntent(intent: Intent?): String? {
        if (intent?.action != NfcAdapter.ACTION_NDEF_DISCOVERED) return null
        return NfcTapProtocol.parseStickerUri(intent.dataString)
    }

    private fun applyRole(role: NfcRoleSwapper.Role) {
        val activity = activeActivity ?: return
        if (!appUnlockedAndHome || stickerWriteTarget != null) return
        val adapter = runCatching { NfcAdapter.getDefaultAdapter(activity) }.getOrNull() ?: return
        when (role) {
            NfcRoleSwapper.Role.HCE -> {
                disableReader(activity, adapter)
                setListenOnly(activity, adapter, listenOnlyWanted(activity))
                currentRoleIsHce = true
            }
            NfcRoleSwapper.Role.READER -> {
                currentRoleIsHce = false
                hceSession.reset()
                setListenOnly(activity, adapter, false)
                enableReader(activity, adapter, forStickerWrite = false)
            }
        }
    }

    private fun enableReader(activity: Activity, adapter: NfcAdapter, forStickerWrite: Boolean) {
        val flags = if (forStickerWrite) {
            NfcAdapter.FLAG_READER_NFC_A or
                NfcAdapter.FLAG_READER_NFC_B or
                NfcAdapter.FLAG_READER_NFC_F or
                NfcAdapter.FLAG_READER_NFC_V or
                NfcAdapter.FLAG_READER_NO_PLATFORM_SOUNDS
        } else {
            NfcAdapter.FLAG_READER_NFC_A or
                NfcAdapter.FLAG_READER_NFC_B or
                NfcAdapter.FLAG_READER_NO_PLATFORM_SOUNDS
        }
        runCatching {
            adapter.enableReaderMode(
                activity,
                { tag -> handleTagDiscovered(activity.applicationContext, tag) },
                flags,
                null,
            )
            readerActive.set(true)
        }
    }

    private fun disableReader(activity: Activity, adapter: NfcAdapter?) {
        if (!readerActive.getAndSet(false)) return
        runCatching { adapter?.disableReaderMode(activity) }
    }

    private fun handleTagDiscovered(appContext: Context, tag: Tag) {
        val writeTarget = stickerWriteTarget
        if (writeTarget != null) {
            val allowOverwrite = stickerWriteAllowOverwrite
            val cb = stickerWriteCallback
            ioExecutor.execute {
                val result = writeStickerTag(appContext, tag, writeTarget, allowOverwrite)
                mainHandler.post { cb?.invoke(result) }
            }
            return
        }
        roleSwapper.holdForExchange(System.currentTimeMillis(), 3_000L)
        ioExecutor.execute {
            try {
                if (tryIsoDepExchange(tag) == Exchange.NOT_MEDROP) tryReadSticker(tag)
            } finally {
                roleSwapper.releaseExchange()
            }
        }
    }

    private enum class Exchange { DONE, FAILED, NOT_MEDROP }

    /** Swaps cards with another MeDrop phone. Every way it can fail says so, unless quiet. */
    private fun tryIsoDepExchange(tag: Tag, quiet: Boolean = false): Exchange {
        fun failed(message: String): Exchange {
            if (!quiet) mainHandler.post { onTapFeedback?.invoke(message) }
            return Exchange.FAILED
        }
        val holdOn = "Hold them together a moment longer"
        val isoDep = IsoDep.get(tag) ?: return Exchange.NOT_MEDROP
        return try {
            isoDep.connect()
            isoDep.timeout = 2_500
            val selectResp = isoDep.transceive(NfcTapProtocol.buildSelectApdu())
            if (selectResp.contentEquals(NfcTapProtocol.SW_OPENING)) {
                return failed("Opening MeDrop on the other phone. Keep holding")
            }
            if (!NfcTapProtocol.parseSelectResponse(selectResp)) {
                return Exchange.NOT_MEDROP
            }
            // Read peer's chunked card payload.
            val first = NfcTapProtocol.parseGetCardResponse(
                isoDep.transceive(NfcTapProtocol.buildGetCardApdu(0)),
                expectedIndex = 0,
            ) ?: return failed(holdOn)
            val assembled = ByteArrayOutputStream(first.total * NfcTapProtocol.MAX_CHUNK_BYTES)
            assembled.write(first.payload)
            for (idx in 1 until first.total) {
                val chunk = NfcTapProtocol.parseGetCardResponse(
                    isoDep.transceive(NfcTapProtocol.buildGetCardApdu(idx)),
                    expectedIndex = idx,
                ) ?: return failed(holdOn)
                if (chunk.total != first.total) return failed(holdOn)
                assembled.write(chunk.payload)
                if (assembled.size() > NfcTapProtocol.MAX_PAYLOAD_BYTES) return failed(holdOn)
            }
            val nowSec = System.currentTimeMillis() / 1000L
            val parsed = NfcTapProtocol.parsePayload(
                bytes = assembled.toByteArray(),
                nowSec = nowSec,
                ownFingerprint = ownFingerprintProvider(),
                replayCache = replayCache,
            )
            val peerPayload = when (parsed) {
                is NfcTapProtocol.ParseResult.Ok -> parsed.value
                is NfcTapProtocol.ParseResult.Err -> return failed(parsed.detail)
            }
            // Send our own chunked payload so both phones learn each other in one tap.
            val ownBytes = outgoingPayloadProvider()
            if (ownBytes == null || ownBytes.isEmpty()) {
                return failed("Turn on receiving first")
            }
            val outChunks = NfcTapProtocol.chunkPayload(ownBytes)
            for (i in outChunks.indices) {
                val resp = isoDep.transceive(NfcTapProtocol.buildPutCardApdu(i, outChunks.size, outChunks[i]))
                if (!NfcTapProtocol.hasStatusOk(resp)) {
                    return failed(holdOn)
                }
            }
            mainHandler.post {
                onTapFeedback?.invoke(null)
                onPeerTapped?.invoke(peerPayload)
            }
            Exchange.DONE
        } catch (_: Exception) {
            failed(holdOn)
        } finally {
            runCatching { isoDep.close() }
        }
    }

    private fun tryReadSticker(tag: Tag) {
        val ndef = Ndef.get(tag) ?: return
        val msg = runCatching {
            ndef.connect()
            ndef.ndefMessage
        }.getOrNull()
        runCatching { ndef.close() }
        if (msg == null) return
        val stickerId = extractStickerIdFromNdef(msg)
        if (stickerId != null) {
            mainHandler.post { onStickerTapped?.invoke(stickerId) }
            return
        }
        // Reader mode keeps the system from opening a link itself. The landing
        // page is for phones without MeDrop, so this one ignores it.
        val link = msg.records.firstNotNullOfOrNull { runCatching { it.toUri()?.toString() }.getOrNull() }
        if (link != null && link != NfcNdefTag.LANDING && NfcNdefTag.isWebLink(link)) {
            mainHandler.post { onLinkTapped?.invoke(link) }
        }
    }

    internal fun extractStickerIdFromNdef(message: NdefMessage?): String? {
        if (message == null) return null
        for (record in message.records) {
            val uri = runCatching { record.toUri()?.toString() }.getOrNull() ?: continue
            val id = NfcTapProtocol.parseStickerUri(uri)
            if (id != null) return id
        }
        return null
    }

    private fun isBlankMessage(msg: NdefMessage?): Boolean {
        if (msg == null) return true
        return msg.records.isEmpty() || msg.records.all { it.tnf == NdefRecord.TNF_EMPTY }
    }

    private fun buildStickerMessage(stickerId: String): NdefMessage {
        val uriRecord = NdefRecord.createUri(NfcTapProtocol.buildStickerUri(stickerId))
        val aarRecord = NdefRecord.createApplicationRecord(NfcTapProtocol.APP_PACKAGE)
        return NdefMessage(arrayOf(uriRecord, aarRecord))
    }

    private fun writeStickerTag(
        appContext: Context,
        tag: Tag,
        targetFingerprint: String,
        allowOverwrite: Boolean,
    ): NfcStickerWriteOutcome {
        val stickerId = NfcTapProtocol.generateStickerId()
        val message = buildStickerMessage(stickerId)
        val ndef = Ndef.get(tag)
        if (ndef != null) {
            return try {
                ndef.connect()
                if (!ndef.isWritable) {
                    return NfcStickerWriteOutcome.Error("This sticker is locked")
                }
                val existing = runCatching { ndef.ndefMessage }.getOrNull() ?: ndef.cachedNdefMessage
                if (!isBlankMessage(existing) && !allowOverwrite) {
                    return NfcStickerWriteOutcome.NeedsOverwriteConfirm
                }
                if (message.byteArrayLength > ndef.maxSize) {
                    return NfcStickerWriteOutcome.Error("Not enough room on this sticker")
                }
                ndef.writeNdefMessage(message)
                if (!NfcTapStore.saveSticker(appContext, stickerId, targetFingerprint)) {
                    return NfcStickerWriteOutcome.Error("Too many stickers saved on this phone")
                }
                NfcStickerWriteOutcome.Written(stickerId)
            } catch (_: Exception) {
                NfcStickerWriteOutcome.Error("Hold the sticker still and try again")
            } finally {
                runCatching { ndef.close() }
            }
        }
        val formatable = NdefFormatable.get(tag)
            ?: return NfcStickerWriteOutcome.Error("This sticker can’t be used")
        return try {
            formatable.connect()
            formatable.format(message)
            if (!NfcTapStore.saveSticker(appContext, stickerId, targetFingerprint)) {
                return NfcStickerWriteOutcome.Error("Too many stickers saved on this phone")
            }
            NfcStickerWriteOutcome.Written(stickerId)
        } catch (_: Exception) {
            NfcStickerWriteOutcome.Error("Hold the sticker still and try again")
        } finally {
            runCatching { formatable.close() }
        }
    }
}
