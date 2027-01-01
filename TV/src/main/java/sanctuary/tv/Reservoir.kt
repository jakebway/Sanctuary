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
 *
 * Opening a video hops around in the file first (beginning, table of contents, the place to resume from). Each hop gets
 * the whole connection to itself. Fetching ahead starts once something is being read through.
 */
class Reservoir(private val path: String, val size: Long, folder: File) {
    private class Chunk(val n: Int, val slot: Int, val goal: Int) {
        @Volatile var filled = 0
        var readers = 0
        var used = 0L
        val whole get() = filled >= goal
    }

    /** One request: a few chunks in a row, handed over as they arrive. */
    private class Run(val chunks: List<Chunk>) {
        @Volatile var cancelled = false
        @Volatile var connection: HttpURLConnection? = null
    }

    /** A place being read from. Some films store the sound far away from the picture, so there can be two. */
    private class Head(val start: Int) { var at = start; val read get() = at - start }

    private val lock = ReentrantLock()
    private val changed = lock.newCondition()
    private val chunks = HashMap<Int, Chunk>()
    private val runs = HashSet<Run>()
    private val heads = ArrayList<Head>() // newest last
    private val last = ((size - 1) / CHUNK).toInt()
    private val slots: Int
    private val free = ArrayDeque<Int>()
    private val file: RandomAccessFile
    @Volatile private var failure: IOException? = null
    @Volatile private var stopped = false
    private var wanted = -1 // the chunk somebody is waiting for right now
    private var jumped = false
    private var clock = 0L
    private var arrived = 0L

    init {
        val name = File.createTempFile("reservoir", ".bin", folder)
        val room = (folder.usableSpace / 2).coerceIn(128L * CHUNK, 2_000_000_000L)
        file = RandomAccessFile(name, "rw")
        name.delete() // it lives on until it's closed, and can't be left behind
        slots = minOf(last + 1L, room / CHUNK).toInt()
        for (i in 0 until slots) free.add(i)
        repeat(LANES + 1) { thread(name = "lane $it", isDaemon = true) { work(it == 0) } } // the first is for what's needed right now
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
                    if (found == null) {
                        if (wanted != n) { wanted = n; changed.signalAll() }
                        changed.await(1, TimeUnit.SECONDS)
                    }
                }
                wanted = -1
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
        val head = heads.find { n >= it.at - 8 && n <= it.at + 8 }
        if (head != null) {
            if (heads.last() !== head) { heads.remove(head); heads.add(head) }
            if (n > head.at) { head.at = n; changed.signalAll() }
            return
        }
        heads.add(Head(n))
        if (heads.size > 2) heads.removeAt(0)
        // Call off downloads that nobody is heading to.
        for (r in runs) if (!r.cancelled && heads.none { h -> r.chunks.any { it.n >= h.at && it.n <= maxOf(far(h), h.at + 1) } }) {
            r.cancelled = true
            r.connection?.let { thread(isDaemon = true) { runCatching { it.disconnect() } } }
        }
        changed.signalAll()
    }

    /** Somebody jumped to another moment: where was being read doesn't matter any more. */
    fun jump() = lock.withLock { jumped = true }

    // ---- Downloading

    private fun busiest() = heads.maxByOrNull { it.read }

    /** How far to fetch ahead: nothing while hopping around, and more and more the longer something is read through. */
    private fun far(head: Head): Int = minOf(last, head.at + when {
        head.read == 0 -> 0
        head !== busiest() -> minOf(slots / 8, 16 + 2 * head.read)
        head.read > 32 -> (slots * 0.8).toInt()
        else -> minOf(slots / 2, 24 + 4 * head.read)
    })

    private fun next(urgent: Boolean): Run? {
        if (wanted >= 0 && wanted !in chunks) return reserve(wanted, 2)
        if (urgent) return null
        for (h in heads.asReversed()) { // what's needed soon, for each reader
            val n = (h.at..minOf(far(h), h.at + 12)).firstOrNull { it !in chunks } ?: continue
            return reserve(n, if (n - h.at < 6) 1 else 4)
        }
        val h = busiest() ?: return null // then as far ahead as there's room for
        val n = (h.at..far(h)).firstOrNull { it !in chunks } ?: return null
        return reserve(n, if (n - h.at < 48) 4 else 8)
    }

    private fun reserve(from: Int, most: Int): Run? {
        val got = ArrayList<Chunk>()
        for (n in from..minOf(last, from + most - 1)) {
            if (n in chunks) break
            val slot = free.removeFirstOrNull() ?: evict() ?: break
            got += Chunk(n, slot, minOf(CHUNK.toLong(), size - n.toLong() * CHUNK).toInt()).also { chunks[n] = it }
        }
        return if (got.isEmpty()) null else Run(got).also { runs += it }
    }

    private fun evict(): Int? {
        val old = chunks.values.filter { c -> c.whole && c.readers == 0 && c.n != wanted && heads.none { c.n >= it.at - 8 && c.n <= far(it) } }.minByOrNull { it.used } ?: return null
        chunks.remove(old.n)
        return old.slot
    }

    private fun work(urgent: Boolean) {
        val buffer = ByteArray(32 * 1024)
        while (true) {
            val run = lock.withLock {
                var r: Run? = null
                while (!stopped && failure == null) { r = next(urgent); if (r != null) break; changed.await(2, TimeUnit.SECONDS) }
                r
            } ?: return
            var attempt = 0
            fun going() = !run.cancelled && !stopped && failure == null
            while (going()) {
                val rest = run.chunks.filter { !it.whole }
                if (rest.isEmpty()) break
                val before = run.chunks.sumOf { it.filled }
                try { receive(run, rest, buffer) } catch (e: Trouble) {
                    if (e.status != 0) lock.withLock { if (going()) { failure = e; changed.signalAll() } }
                } catch (_: Exception) { /* the phone may be changing networks. Keep at it: there may be minutes left to watch. */ }
                if (run.chunks.sumOf { it.filled } > before) attempt = 0
                if (going() && run.chunks.any { !it.whole }) runCatching { Thread.sleep(minOf(4000L, 300L shl minOf(attempt++, 4))) }
            }
            lock.withLock {
                runs -= run
                for (c in run.chunks) if (!c.whole) { chunks.remove(c.n); free.add(c.slot) }
                changed.signalAll()
            }
        }
    }

    private fun receive(run: Run, rest: List<Chunk>, buffer: ByteArray) {
        val from = rest[0].n.toLong() * CHUNK + rest[0].filled
        val to = rest.last().n.toLong() * CHUNK + rest.last().goal - 1
        val (c, used) = Phone.request(path, patience = 15000, headers = mapOf("Range" to "bytes=$from-$to", "Accept-Encoding" to "identity"))
        run.connection = c
        if (run.cancelled) return
        val status = c.responseCode
        if (status == 401) { c.errorStream?.close(); return Phone.signInAgain(used) }
        if (status in 400..499) throw Trouble(if (status == 404) "Your iPhone doesn't have this any more." else "Your iPhone answered $status.", status)
        if (status != 206) throw IOException("answered $status")
        if (c.getHeaderField("Content-Range")?.substringAfter('/')?.toLongOrNull() != size) throw Trouble("Your iPhone changed this video. Go back and open it again.", 409)
        c.inputStream.use { stream ->
            for (chunk in rest) while (!chunk.whole) {
                val some = stream.read(buffer, 0, minOf(buffer.size, chunk.goal - chunk.filled))
                if (some < 0) throw IOException("cut short")
                if (run.cancelled || stopped) return
                synchronized(file) { file.seek(chunk.slot.toLong() * CHUNK + chunk.filled); file.write(buffer, 0, some) }
                lock.withLock { chunk.filled += some; arrived = SystemClock.elapsedRealtime(); changed.signalAll() }
            }
        }
    }

    // ---- For the player

    /** Is anything coming in? */
    fun arriving(): Boolean = lock.withLock { SystemClock.elapsedRealtime() - arrived < 5000 }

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
            runs.mapNotNull { it.connection }
        }
        thread(isDaemon = true) {
            for (c in open) runCatching { c.disconnect() }
            synchronized(file) { runCatching { file.close() } }
        }
    }

    companion object {
        const val CHUNK = 128 * 1024
        const val LANES = 5
    }
}
