package dev.deviceshare.android

import android.content.Context
import bindings.Session
import org.json.JSONArray
import java.io.File

/** One batch of copies made for sending, as the cleanup sees it. */
internal data class OutboxBatch(val path: String, val changedAt: Long)

/** A send that names files by path. */
internal data class OutboxJob(val status: String, val path: String)

/**
 * The private copies of files picked for sending. The originals are never here.
 */
internal object Outbox {
    private const val STILL_COPYING_MS = 10 * 60_000L
    private const val RETRY_MS = 7L * 24 * 60 * 60_000L
    private val over = setOf("complete", "expired")
    private val retryable = setOf("failed", "cancelled")

    fun dir(context: Context) = File(context.filesDir, "outbox")

    /** Which batches nothing needs any more. */
    fun removable(batches: List<OutboxBatch>, jobs: List<OutboxJob>, now: Long, settleMs: Long = STILL_COPYING_MS): List<String> =
        batches.filter { batch ->
            // By name: the engine may spell the folder above it differently.
            val users = jobs.filter { "/outbox/${batch.path.substringAfterLast('/')}/" in it.path }
            val age = now - batch.changedAt
            when {
                age < settleMs -> false
                users.any { it.status !in over && it.status !in retryable } -> false
                users.any { it.status in retryable } -> age > RETRY_MS
                else -> true
            }
        }.map { it.path }

    /**
     * Removes copies that were sent. It does nothing while a page or a
     * LocalSend transfer may still be reading them. Returns how many went, or
     * null when it had to leave them.
     */
    fun sweep(context: Context, session: Session, view: HomeView, settleMs: Long = STILL_COPYING_MS): Int? {
        if (parseGuestView(session.call("GET", "guest", "")) != null) return null
        val raw = session.call("GET", "queue", "")
        val queue = if (raw.trim() == "null") JSONArray() else JSONArray(raw)
        val rows = List(queue.length()) { queue.getJSONObject(it) }
        val known = rows.map { it.optString("id") }.toSet()
        if (view.sending.any { it.id !in known && !isFinishedSend(it) }) return null
        val batches = dir(context).listFiles().orEmpty().map { child ->
            OutboxBatch(child.absolutePath, child.walkTopDown().maxOf { it.lastModified() })
        }
        val jobs = rows.flatMap { row ->
            val status = row.optString("status")
            val files = row.optJSONArray("files") ?: JSONArray()
            val paths = row.optJSONArray("paths") ?: JSONArray()
            List(files.length()) { OutboxJob(status, files.getJSONObject(it).optString("path")) } +
                List(paths.length()) { OutboxJob(status, paths.optString(it)) }
        }
        return removable(batches, jobs, System.currentTimeMillis(), settleMs).count { File(it).deleteRecursively() }
    }
}
