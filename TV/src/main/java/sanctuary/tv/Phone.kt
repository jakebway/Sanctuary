package sanctuary.tv

import android.content.Context
import android.content.SharedPreferences
import android.media.MediaCodecList
import android.media.MediaFormat
import android.net.Uri
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.security.SecureRandom

/** Something went wrong, in words for people. */
class Trouble(message: String, val status: Int = 0) : IOException(message)

/** One movie or song, as the iPhone describes it. */
data class Item(
    val id: String, val title: String, val file: String, val folder: String, val video: Boolean, val ext: String,
    val size: Long, val added: Long, val art: Boolean, val small: Long, val lightened: Boolean,
)

data class Position(val at: Double, val duration: Double, val since: Double)

/** Talks to the iPhone, the same way the website does. */
object Phone {
    private lateinit var memory: SharedPreferences
    private var cookie = ""
    private val signingIn = Any()

    val address get() = memory.getString("address", "")!!
    private val password get() = memory.getString("password", "")!!
    val known get() = address.isNotEmpty() && password.isNotEmpty()

    fun begin(context: Context) {
        memory = context.getSharedPreferences("phone", Context.MODE_PRIVATE)
        cookie = memory.getString("cookie", "")!!
    }

    fun forget() {
        cookie = ""
        memory.edit().remove("password").remove("cookie").apply()
    }

    /** Makes a full address out of whatever was typed. "tail1234" is enough, since the rest is always the same. */
    fun tidy(typed: String): String {
        val plain = typed.trim().lowercase().replace(" ", "")
        if (plain.isEmpty()) throw Trouble("Type the address first. It's in the Sanctuary app on your iPhone.")
        val atHome = Regex("^http://(10\\.|192\\.168\\.|172\\.(1[6-9]|2\\d|3[01])\\.|127\\.)[\\d.]+(:\\d+)?(/.*)?$").matches(plain)
        var host = plain.substringAfter("://").substringBefore('/').substringBefore('?')
        if (atHome) return "http://$host"
        if (!host.contains('.')) host = "sanctuary.$host"
        if (Regex("^[a-z0-9-]+\\.[a-z0-9-]+$").matches(host) && host.startsWith("sanctuary")) host += ".ts.net"
        if (!Regex("^[a-z0-9.-]+(:\\d+)?$").matches(host)) throw Trouble("That address doesn't look right.")
        return "https://$host"
    }

    /** Signs in, and remembers how if it worked. Not for the main thread. */
    fun connect(typed: String, password: String) {
        val address = tidy(typed)
        val fresh = login(address, password.trim())
        cookie = fresh
        memory.edit().putString("address", address).putString("password", password.trim()).putString("cookie", fresh).apply()
    }

    private fun login(address: String, password: String): String {
        val c = open("$address/api/login", "POST")
        try {
            c.doOutput = true
            c.outputStream.use { it.write(JSONObject().put("password", password).toString().toByteArray()) }
            val status = c.responseCode
            if (status != 200) throw Trouble(words(c).ifEmpty { "That address isn't a Sanctuary." }.take(200), status)
            return c.headerFields.entries.filter { it.key.equals("Set-Cookie", true) }.flatMap { it.value }
                .map { it.substringBefore(';') }.firstOrNull { it.startsWith("sanctuary=") } ?: throw Trouble("That address isn't a Sanctuary.")
        } catch (e: Trouble) { throw e } catch (e: IOException) { throw unreachable() } finally { c.disconnect() }
    }

    private fun unreachable() = Trouble("Can't reach your iPhone. Check that Sanctuary is on.")

    /** The sign-in lasts a month. When it runs out, this signs in again by itself. */
    fun signInAgain(stale: String) = synchronized(signingIn) {
        if (cookie != stale) return
        if (!known) throw Trouble("Please sign in again.", 401)
        try { cookie = login(address, password) } catch (e: Trouble) {
            throw if (e.status == 403) Trouble("The password changed. Please sign in again.", 401) else e
        }
        memory.edit().putString("cookie", cookie).apply()
    }

    private fun open(url: String, method: String): HttpURLConnection = (URL(url).openConnection() as HttpURLConnection).apply {
        requestMethod = method
        connectTimeout = 12000
        readTimeout = 20000
        instanceFollowRedirects = false
    }

    private fun words(c: HttpURLConnection): String {
        val text = (if (c.responseCode < 400) c.inputStream else c.errorStream)?.use { it.readBytes().toString(Charsets.UTF_8) }?.trim() ?: ""
        return if (c.responseCode >= 400 && text.startsWith("<")) "" else text
    }

    /** A request that's ready to be read from, and the sign-in that it used. */
    fun request(path: String, method: String = "GET", body: ByteArray? = null, patience: Int = 20000, headers: Map<String, String> = emptyMap()): Pair<HttpURLConnection, String> {
        val used = cookie
        val c = open(address + path, method)
        c.readTimeout = patience
        c.setRequestProperty("Cookie", used)
        for ((k, v) in headers) c.setRequestProperty(k, v)
        if (body != null) { c.doOutput = true; c.setFixedLengthStreamingMode(body.size); c.outputStream.use { it.write(body) } }
        return c to used
    }

    /** One question, one answer. Not for the main thread. */
    fun fetch(path: String, method: String = "GET", body: ByteArray? = null, patience: Int = 20000): ByteArray {
        for (attempt in 0..1) {
            try {
                val (c, used) = request(path, method, body, patience)
                val status = c.responseCode
                if (status == 401 && attempt == 0) { words(c); signInAgain(used); continue }
                if (status >= 300) throw Trouble(words(c).ifEmpty { "Your iPhone answered $status." }, status)
                return c.inputStream.use { it.readBytes() }
            } catch (e: Trouble) { throw e } catch (e: IOException) { throw unreachable() }
        }
        throw Trouble("Please sign in again.", 401)
    }

    suspend fun ask(path: String, method: String = "GET", json: JSONObject? = null, body: ByteArray? = null, patience: Int = 20000): String =
        withContext(Dispatchers.IO) {
            fetch(path, if (json != null || body != null) "POST" else method, body ?: json?.toString()?.toByteArray(), patience).toString(Charsets.UTF_8)
        }

    fun part(text: String): String = Uri.encode(text)

    suspend fun library(): Pair<List<Item>, Map<String, Position>> {
        val all = JSONObject(ask("/api/library"))
        val list = all.getJSONArray("items")
        val items = List(list.length()) { i ->
            val o = list.getJSONObject(i)
            Item(o.getString("id"), o.getString("title"), o.getString("file"), o.optString("folder"), o.getString("kind") == "video", o.getString("ext"),
                o.getLong("size"), o.optLong("added"), o.optBoolean("art"), o.optLong("small"), o.optBoolean("lightened"))
        }
        val places = all.optJSONObject("positions") ?: JSONObject()
        return items to places.keys().asSequence().associateWith { id ->
            places.getJSONObject(id).let { Position(it.optDouble("at", 0.0), it.optDouble("duration", 0.0), it.optDouble("when", 0.0)) }
        }
    }

    /** Lets the iPhone know that this TV can play the lighter versions, so it knows if originals can go. */
    suspend fun introduce() {
        val id = memory.getString("player", null) ?: ByteArray(12).also { SecureRandom().nextBytes(it) }.joinToString("") { "%02x".format(it) }
            .also { memory.edit().putString("player", it).apply() }
        ask("/api/player", json = JSONObject().put("id", id).put("lighter", playsLighter))
    }

    val playsLighter by lazy {
        runCatching { MediaCodecList(MediaCodecList.REGULAR_CODECS).findDecoderForFormat(MediaFormat.createVideoFormat("video/hevc", 1920, 1080)) != null }.getOrDefault(false)
    }
}
