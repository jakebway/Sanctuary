package sanctuary.tv

import android.os.SystemClock
import java.io.File
import java.io.IOException
import java.io.InterruptedIOException
import java.io.RandomAccessFile
import java.net.HttpURLConnection
import java.util.concurrent.TimeUnit
import java.util.concurrent.locks.ReentrantLock
import kotlin.concurrent.thread
import kotlin.concurrent.withLock

/**
 * Downloads a file over several connections at once and keeps as much of what's coming up as there's room for on the TV.
 * It's the website's loader (Web/loader.js, docs/speed.md) for Android: the phone's upload loses packets now and then,
 * which slows down only one of the connections, and what's already here carries the video through a lost signal.
 */
class Reservoir(private val path: String, val size: Long, folder: File) {
    private class Chunk(val n: Int, val slot: Int) {
        @Volatile var filled = 0
        @Volatile var cancelled = false
        @Volatile var connection: HttpURLConnection? = null
        var whole = false
        var readers = 0
        var used = 0L
    }

    /** A place being read from. Some films store the sound far away from the picture, so there can be two. */
    private class Head(var at: Int) { var reads = 1 }

    private val lock = ReentrantLock()
    private val changed = lock.newCondition()
    private val chunks = HashMap<Int, Chunk>()
    private val heads = ArrayList<Head>() // newest last
    private val last = ((size - 1) / CHUNK).toInt()
    private val slots: Int
    private val free = ArrayDeque<Int>()
    private val file: RandomAccessFile
    @Volatile private var failure: IOException? = null
    private var jumped = false
    private var clock = 0L
    @Volatile private var stopped = false
    private val arrivals = ArrayDeque<Pair<Long, Int>>()

    init {
        val name = File.createTempFile("reservoir", ".bin", folder)
        val room = (folder.usableSpace * 0.6).toLong().coerceIn(32L * CHUNK, 2_000_000_000L)
        file = RandomAccessFile(name, "rw")
        name.delete() // it lives on until it's closed, and can't be left behind
        slots = minOf(last + 1L, room / CHUNK).toInt()
        for (i in 0 until slots) free.add(i)
        repeat(LANES) { thread(name = "lane $it", isDaemon = true) { work() } }
    }

    // ---- Reading

    /** Waits until there's something at this place, and returns how much was read. */
    fun read(at: Long, into: ByteArray, offset: Int, length: Int): Int {
        if (at >= size) return -1
        val n = (at / CHUNK).toInt()
        val inside = (at % CHUNK).toInt()
        var found: Chunk? = null
        try {
            lock.lockInterruptibly()
            try {
                follow(n)
                while (found == null) {
                    failure?.let { throw it }
                    if (stopped) throw IOException("stopped")
                    found = chunks[n]?.takeIf { it.filled > inside }
                    if (found == null) changed.await(1, TimeUnit.SECONDS)
                }
                found.used = ++clock
                found.readers++
            } finally { lock.unlock() }
        } catch (_: InterruptedException) { throw InterruptedIOException() }
        val chunk = found!!
        try {
            val some = minOf(length, chunk.filled - inside)
            synchronized(file) { file.seek(chunk.slot.toLong() * CHUNK + inside); file.readFully(into, offset, some) }
            return some
        } finally { lock.withLock { chunk.readers-- } }
    }

    private fun follow(n: Int) {
        if (jumped) { jumped = false; heads.clear() }
        val head = heads.find { n >= it.at - 4 && n <= it.at + 4 }
        if (head != null) {
            if (heads.last() !== head) { heads.remove(head); heads.add(head) }
            if (n != head.at) { head.at = n; head.reads++; changed.signalAll() }
            return
        }
        heads.add(Head(n))
        if (heads.size > 2) heads.removeAt(0)
        // Call off downloads that nobody is heading to.
        for (c in chunks.values) if (!c.whole && heads.none { c.n >= it.at && c.n <= it.at + NEAR }) {
            c.cancelled = true
            c.connection?.let { thread(isDaemon = true) { runCatching { it.disconnect() } } }
        }
        changed.signalAll()
    }

    /** Somebody jumped to another moment: where was being read doesn't matter any more. */
    fun jump() = lock.withLock { jumped = true }

    // ---- Downloading

    private fun far(head: Head): Int = if (head === busiest()) minOf(last, head.at + if (head.reads < 2) NEAR else (slots * 0.8).toInt()) else minOf(last, head.at + NEAR)
    private fun busiest() = heads.maxByOrNull { it.reads }

    /** The next piece to fetch: what's needed soon first, then as far ahead as there's room for. */
    private fun next(): Chunk? {
        fun missing(from: Int, to: Int): Int? { for (n in from..to) if (n !in chunks) return n; return null }
        val n = heads.asReversed().firstNotNullOfOrNull { missing(it.at, minOf(last, it.at + minOf(NEAR, slots / 4))) }
            ?: busiest()?.let { missing(it.at, far(it)) } ?: return null
        val slot = free.removeFirstOrNull() ?: run {
            val old = chunks.values.filter { c -> c.whole && c.readers == 0 && heads.none { c.n >= it.at - 2 && c.n <= far(it) } }.minByOrNull { it.used } ?: return null
            chunks.remove(old.n)
            old.slot
        }
        return Chunk(n, slot).also { chunks[n] = it }
    }

    private fun work() {
        val buffer = ByteArray(32 * 1024)
        while (true) {
            val chunk = lock.withLock {
                var c: Chunk? = null
                while (!stopped && failure == null) { c = next(); if (c != null) break; changed.await(2, TimeUnit.SECONDS) }
                c
            } ?: return
            var attempt = 0
            val goal = minOf(CHUNK.toLong(), size - chunk.n.toLong() * CHUNK).toInt()
            while (chunk.filled < goal && !chunk.cancelled && !stopped && failure == null) {
                val before = chunk.filled
                try { receive(chunk, goal, buffer) } catch (e: Trouble) {
                    if (e.status != 0) lock.withLock { if (!chunk.cancelled && !stopped) { failure = e; changed.signalAll() } }
                } catch (_: Exception) { /* the phone may be changing networks. Keep at it: there may be minutes left to watch. */ }
                if (chunk.filled > before) attempt = 0
                if (chunk.filled < goal && !chunk.cancelled && !stopped) Thread.sleep(minOf(4000L, 300L shl minOf(attempt++, 4)))
            }
            lock.withLock {
                chunk.connection = null
                if (chunk.filled >= goal) chunk.whole = true
                else if (chunks[chunk.n] === chunk) { chunks.remove(chunk.n); free.add(chunk.slot) }
                changed.signalAll()
            }
        }
    }

    private fun receive(chunk: Chunk, goal: Int, buffer: ByteArray) {
        val from = chunk.n.toLong() * CHUNK + chunk.filled
        val to = chunk.n.toLong() * CHUNK + goal - 1
        val (c, used) = Phone.request(path, patience = 15000, headers = mapOf("Range" to "bytes=$from-$to", "Accept-Encoding" to "identity"))
        chunk.connection = c
        if (chunk.cancelled) return
        val status = c.responseCode
        if (status == 401) { c.errorStream?.close(); return Phone.signInAgain(used) }
        if (status in 400..499) throw Trouble(if (status == 404) "Your iPhone doesn't have this any more." else "Your iPhone answered $status.", status)
        if (status != 206) throw IOException("answered $status")
        if (c.getHeaderField("Content-Range")?.substringAfter('/')?.toLongOrNull() != size) throw Trouble("Your iPhone changed this video. Go back and open it again.", 409)
        c.inputStream.use { stream ->
            while (chunk.filled < goal) {
                val some = stream.read(buffer, 0, minOf(buffer.size, goal - chunk.filled))
                if (some < 0) break
                lock.withLock {
                    if (chunk.cancelled || stopped) return
                }
                synchronized(file) { file.seek(chunk.slot.toLong() * CHUNK + chunk.filled); file.write(buffer, 0, some) }
                lock.withLock {
                    chunk.filled += some
                    arrivals.add(SystemClock.elapsedRealtime() to some)
                    while (arrivals.size > 2000) arrivals.removeFirst()
                    changed.signalAll()
                }
            }
        }
    }

    // ---- For the player

    /** Is anything coming in? */
    fun arriving(): Boolean = lock.withLock { arrivals.isNotEmpty() && SystemClock.elapsedRealtime() - arrivals.last().first < 5000 }

    /** Bytes that are here and follow on from where the picture is being read. */
    fun ready(): Long = lock.withLock {
        val head = busiest() ?: return 0
        var n = head.at + 1
        while (chunks[n]?.whole == true) n++
        (n - 1L - head.at) * CHUNK
    }

    fun stop() {
        val open = lock.withLock {
            if (stopped) return
            stopped = true
            changed.signalAll()
            chunks.values.mapNotNull { it.connection }
        }
        thread(isDaemon = true) {
            for (c in open) runCatching { c.disconnect() }
            synchronized(file) { runCatching { file.close() } }
        }
    }

    companion object {
        const val CHUNK = 512 * 1024
        const val LANES = 5
        const val NEAR = 10
    }
}
