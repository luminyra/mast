package dev.luminyra.mast

import kotlin.concurrent.Volatile
import kotlin.time.Clock
import kotlin.time.Instant
import kotlin.uuid.Uuid
import kotlinx.atomicfu.locks.reentrantLock
import kotlinx.atomicfu.locks.withLock as locked
import kotlinx.coroutines.delay
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.io.IOException
import kotlinx.serialization.json.*

/** One app, environment and identity. Discard this instance on an account change. */
class MastSession(
    private val client: MastClient,
    private val env: String,
    private val ttlMs: Long = 60_000,
    private val exposureIntervalMs: Long = 3_600_000,
    private val capacity: Int = 1000,
    private val nowMs: () -> Long = { Clock.System.now().toEpochMilliseconds() },
) {
    init { require(env.isNotBlank() && ttlMs >= 0 && exposureIntervalMs >= 0 && capacity > 0) }

    private val cache = Mutex()
    private val sending = Mutex()
    private var snapshot: FlagSnapshot? = null
    private var checkedAt = 0L
    private val lock = reentrantLock()
    private val queue = ArrayDeque<MastEvent>()
    private val exposures = mutableMapOf<Pair<String, String>, Long>()
    val pending get() = lock.locked { queue.size }
    @Volatile var dropped: Long = 0
        private set

    /** Cached reads tolerate transient transport failures. Explicit refreshes always report errors. */
    suspend fun snapshot(force: Boolean = false): FlagSnapshot = cache.withLock {
        val previous = snapshot
        if (!force && previous != null && nowMs() - checkedAt in 0 until ttlMs) return previous
        try {
            client.snapshot(env, previous).also {
                snapshot = it
                checkedAt = nowMs()
            }
        } catch (e: IOException) {
            if (force || previous == null || (e is HttpError && e.status != 429 && e.status !in 500..599)) throw e
            previous
        }
    }

    suspend fun invalidate() = cache.withLock { snapshot = null }

    suspend fun boolean(key: String, default: Boolean = false) =
        evaluate(key, default) { it.nonString()?.booleanOrNull }

    suspend fun string(key: String, default: String = "") =
        evaluate(key, default) { (it as? JsonPrimitive)?.takeIf { v -> v.isString }?.content }

    suspend fun long(key: String, default: Long = 0) =
        evaluate(key, default) { it.nonString()?.longOrNull }

    suspend fun double(key: String, default: Double = 0.0) =
        evaluate(key, default) { it.nonString()?.doubleOrNull?.takeIf(Double::isFinite) }

    suspend fun json(key: String, default: JsonElement = JsonNull) = evaluate(key, default) { it }

    private fun JsonElement.nonString() = (this as? JsonPrimitive)?.takeUnless { it.isString }

    private suspend fun <T : Any> evaluate(key: String, default: T, read: (JsonElement) -> T?): T {
        val flag = snapshot().flags[key] ?: return default
        val value = read(flag.value) ?: return default
        val variant = flag.variant?.takeIf { it.isNotBlank() } ?: return value
        lock.locked {
            val now = nowMs()
            val id = key to variant
            if (exposures[id]?.let { now - it in 0 until exposureIntervalMs } != true) {
                if (exposures.size >= capacity) {
                    exposures.entries.removeAll { now - it.value !in 0 until exposureIntervalMs }
                }
                if (track("\$mast.exposure", buildJsonObject { put("flag", key); put("variant", variant) })) {
                    if (exposures.size >= capacity) exposures.remove(exposures.keys.first())
                    exposures[id] = now
                }
            }
        }
        return value
    }

    /** False means the bounded in-memory queue is full. No identity fields may be overridden. */
    fun track(name: String, properties: JsonObject? = null, value: Double? = null): Boolean = lock.locked {
        require(name.isNotBlank() && value?.isFinite() != false)
        if (queue.size >= capacity) {
            dropped++
            return false
        }
        queue.addLast(MastEvent(
            name = name, eventId = Uuid.random().toString(), env = env,
            anonymousId = client.anonymousId, properties = properties, value = value,
            occurredAt = Instant.fromEpochMilliseconds(nowMs()).toString(),
        ))
        true
    }

    /** Send one batch. Transport failures keep the same IDs queued; a partial result is final. */
    suspend fun flush(limit: Int = 500): IngestResult? = sending.withLock {
        require(limit in 1..500)
        val events = lock.locked { queue.take(limit) }
        if (events.isEmpty()) return null
        val result = client.ingest(MastBatch(events))
        lock.locked { repeat(events.size) { queue.removeFirst() } }
        result
    }

    /** Cancel the calling coroutine to stop periodic delivery. */
    suspend fun runReporter(
        intervalMs: Long = 10_000,
        onResult: (IngestResult) -> Unit = {},
        onError: (IOException) -> Unit = {},
    ) {
        require(intervalMs > 0)
        while (true) {
            delay(intervalMs)
            try {
                flush()?.let(onResult)
            } catch (e: IOException) {
                onError(e)
                if (e is HttpError && e.status != 429 && e.status !in 500..599) throw e
            }
        }
    }
}
