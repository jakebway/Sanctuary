package sanctuary.tv

import android.content.Context
import android.graphics.Rect
import android.text.Html
import android.text.SpannableStringBuilder
import android.text.Spanned
import android.text.style.BackgroundColorSpan
import android.view.KeyEvent
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.LinearLayout
import android.widget.ScrollView
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.util.Locale
import kotlin.math.abs

/** The menu on the right side of the player: a list of rows, and what Back does in it. */
class Panel(c: Context) : ScrollView(c) {
    private val rows = LinearLayout(c).apply { orientation = LinearLayout.VERTICAL }
    private var up: (() -> Unit)? = null
    var open = false
        set(on) { field = on; visibility = if (on) VISIBLE else GONE }
    init {
        background = box(0xF51B1924.toInt(), 18, GOLD.fade(.3f))
        setPadding(10.dp, 10.dp, 10.dp, 10.dp)
        isVerticalScrollBarEnabled = false
        visibility = GONE
        addView(rows, LayoutParams(FILL, WRAP))
    }
    /** keep: the same menu with something changed, so the selection stays where it was. */
    fun fill(views: List<View>, keep: Boolean, back: (() -> Unit)?) {
        up = back
        val all = (0 until rows.childCount).map { rows.getChildAt(it) }
        val was = if (keep) all.indexOfFirst { it.hasFocus() } else -1
        val name = all.getOrNull(was)?.contentDescription
        val top = scrollY
        descendantFocusability = FOCUS_BLOCK_DESCENDANTS
        rows.removeAllViews()
        for (v in views) rows.addView(v, LinearLayout.LayoutParams(FILL, WRAP))
        descendantFocusability = FOCUS_AFTER_DESCENDANTS
        if (!open) return
        val to = views.firstOrNull { was >= 0 && name != null && it.contentDescription == name && it.isFocusable } ?: views.getOrNull(was)?.takeIf { it.isFocusable } ?: views.firstOrNull { it.isFocusable }
        to?.requestFocus()
        if (was >= 0) scrollTo(0, top) else scrollTo(0, 0)
    }
    fun back(): Boolean { val go = up ?: return false; up = null; go(); return true }
    override fun focusSearch(from: View?, way: Int): View? { // stay in the menu until Back
        val next = super.focusSearch(from, way)
        var v = next
        while (v != null && v !== this) v = v.parent as? View
        return if (v == null) from else next
    }
}

/** One row of the menu. With a value, left and right change it. */
private class Choice(c: Context, label: String, note: String?, on: Boolean, value: String? = null, change: ((Int) -> Unit)? = null, press: (() -> Unit)?) : LinearLayout(c) {
    private val turn = change
    init {
        pad(12, 9)
        gravity = android.view.Gravity.CENTER_VERTICAL
        val words = c.column(c.text(label, 16, if (on) ACCENT else TEXT, if (on) Fonts.semi else Fonts.medium, 3), if (!note.isNullOrEmpty()) c.text(note, 13, QUIET, lines = 3) else null, gap = 2)
        addView(words, LayoutParams(0, WRAP, 1f))
        if (value != null) addView(c.text(if (change != null) "‹  $value  ›" else value, 16, TEXT, Fonts.semi, 1), LayoutParams(WRAP, WRAP).apply { leftMargin = 12.dp })
        contentDescription = label
        isFocusable = true
        isClickable = true
        setOnClickListener { if (press != null) press() else turn?.invoke(1) }
    }
    override fun onKeyDown(code: Int, event: KeyEvent): Boolean {
        val way = when (code) { KeyEvent.KEYCODE_DPAD_LEFT -> -1; KeyEvent.KEYCODE_DPAD_RIGHT -> 1; else -> 0 }
        if (way != 0 && turn != null) { turn.invoke(way); return true }
        return super.onKeyDown(code, event)
    }
    override fun onFocusChanged(on: Boolean, way: Int, from: Rect?) { super.onFocusChanged(on, way, from); background = if (on) box(0x22FFFFFF, 12, GOLD, 2) else null }
}

/**
 * Captions, as on the website (Engine/media/web/captions.js): the same choices on every device, found online by
 * themselves if that's on, synced to the voices by the iPhone, and searched in the menu.
 */
class Captions(private val main: Main, private val item: Item, private val panel: Panel, private val tell: (String) -> Unit,
               private val changed: (Boolean) -> Unit, private val style: (Float, Boolean) -> Unit) {
    private class Cue(val start: Double, val end: Double, private val words: String) {
        val text: Spanned by lazy { Html.fromHtml(words, Html.FROM_HTML_MODE_LEGACY) }
    }
    private data class Kept(val key: String, val name: String, val lang: String, val source: String, val sure: Boolean?)
    private data class Online(val id: String, val lang: String, val release: String, val exact: Boolean)

    private var choices = JSONObject()
    private var list = listOf<Kept>()
    private var chosen: Kept? = null
    private var cues = listOf<Cue>()
    private var shift = 0.0
    private var search: Job? = null
    private val jobs = ArrayList<Job>()
    private var sending: Job? = null
    private var closed = false
    private var view = 0
    var dark = false
        set(on) { field = on; last = null }

    // ---- Showing

    private var last: List<Cue>? = null
    private var painted: CharSequence = ""
    /** What to show at this moment. */
    fun at(second: Double): CharSequence {
        val now = cues.filter { second >= it.start + shift && second < it.end + shift }
        if (now == last) return painted
        last = now
        val out = SpannableStringBuilder()
        for (c in now) { if (out.isNotEmpty()) out.append('\n'); out.append(c.text) }
        if (dark && out.isNotEmpty()) out.setSpan(BackgroundColorSpan(0xB8000000.toInt()), 0, out.length, Spanned.SPAN_EXCLUSIVE_EXCLUSIVE)
        painted = out
        return out
    }

    private fun parse(text: String) = Regex("^(\\d+):(\\d+):([\\d.]+) --> (\\d+):(\\d+):([\\d.]+)\\n((?:.+\\n?)+)", RegexOption.MULTILINE).findAll(text.replace("\r", "")).map { m ->
        val (a, b, c, d, e, f, words) = m.destructured
        Cue(a.toInt() * 3600 + b.toInt() * 60 + c.toDouble(), d.toInt() * 3600 + e.toInt() * 60 + f.toDouble(), words.trim().replace("\n", "<br>"))
    }.toList()

    // ---- Choices, kept on the iPhone

    private fun set(key: String, value: Any?) {
        if (value == null) choices.remove(key) else choices.put(key, value)
        val before = sending
        sending = main.scope.launch { before?.join(); try { Phone.ask("/api/choices", json = JSONObject().put(key, value ?: JSONObject.NULL)) } catch (_: Trouble) {} }
    }
    private val automatic get() = choices.optBoolean("caption-auto", false)
    private val preferred get() = choices.optString("caption-language").ifEmpty { Locale.getDefault().language.ifEmpty { "en" } }
    private val look get() = choices.optJSONObject("caption-look") ?: JSONObject()
    private val big get() = look.optDouble("size", 1.0)
    private val boxed get() = look.optBoolean("box", false)
    private fun shiftKey(c: Kept) = "caption-shift-${item.id}-${c.key}"
    private fun restyle() = style(big.toFloat(), boxed)

    private val odd = mapOf("pob" to "pt-BR", "zht" to "zh-Hant", "zhe" to "zh", "scc" to "sr", "spl" to "es-419", "ell" to "el", "nob" to "no")
    private val long by lazy { Locale.getISOLanguages().associateBy({ runCatching { Locale(it).isO3Language }.getOrDefault("") }, { it }) + mapOf("fre" to "fr", "ger" to "de", "dut" to "nl", "chi" to "zh", "cze" to "cs", "gre" to "el", "rum" to "ro", "slo" to "sk", "ice" to "is", "per" to "fa", "may" to "ms", "alb" to "sq", "arm" to "hy", "geo" to "ka", "mac" to "mk", "baq" to "eu", "wel" to "cy", "bur" to "my") }
    /** "eng", "en" and "en-US" are all "en". */
    private fun plain(code: String): String {
        if (code.isEmpty() || code == "und") return ""
        val short = Locale.forLanguageTag(odd[code] ?: code).language.ifEmpty { code }
        return long[short] ?: short
    }
    private fun named(code: String): String {
        val tag = odd[code] ?: plain(code).ifEmpty { code }
        return Locale.forLanguageTag(tag).getDisplayName(Locale.ENGLISH).ifEmpty { code }
    }
    private fun label(c: Kept): String {
        val language = if (c.lang.isNotEmpty() && c.lang != "und") named(c.lang) else ""
        return when {
            c.source == "added" -> c.name
            c.source == "found" -> language.ifEmpty { c.name }
            language.isNotEmpty() && c.name.isNotEmpty() && !c.name.equals(language, true) -> "$language (${c.name})"
            else -> language.ifEmpty { c.name.ifEmpty { "Captions" } }
        }
    }

    // ---- Loading, finding and syncing

    private fun job(work: suspend () -> Unit) = main.scope.launch {
        try { work() } catch (e: Trouble) { if (!closed) tell(e.message ?: "") }
    }.also { jobs.removeAll { j -> j.isCompleted }; jobs += it }

    fun open() {
        job {
            choices = try { JSONObject(Phone.ask("/api/choices")) } catch (_: Trouble) { JSONObject() }
            restyle()
            withContext(Dispatchers.Default) { long } // takes a slow TV a while too
            list = try { fetchList() } catch (_: Trouble) { emptyList() }
            if (panel.open) menu(true)
            val before = choices.optString("caption-${item.id}")
            if (before == "off" || chosen != null) return@job
            val same = list.find { it.key == before }
            if (same != null) { choose(same, false); fit(same) } else if (automatic) findByItself()
        }
    }

    fun close() { closed = true; jobs.forEach { it.cancel() } }

    private suspend fun fetchList(): List<Kept> {
        val all = JSONArray(Phone.ask("/api/captions/${item.id}", patience = 120000))
        return List(all.length()) { i ->
            val o = all.getJSONObject(i)
            Kept(o.getString("key"), o.optString("name"), o.optString("lang"), o.optString("source"), o.optJSONObject("synced")?.optBoolean("sure"))
        }
    }

    private suspend fun choose(c: Kept?, remember: Boolean = true) {
        chosen = c
        cues = emptyList()
        shift = c?.let { choices.optDouble(shiftKey(it), 0.0) } ?: 0.0
        if (remember) set("caption-${item.id}", c?.key ?: "off")
        changed(c != null)
        if (c != null) load(c)
    }

    private suspend fun load(c: Kept) {
        val text = try { Phone.ask("/captions/${item.id}/${c.key}", patience = 180000) } catch (e: Trouble) { if (chosen?.key == c.key) { chosen = null; changed(false) }; throw e }
        if (chosen?.key == c.key) {
            val all = withContext(Dispatchers.Default) { parse(text) } // a whole film's worth takes a slow TV a while
            if (chosen?.key == c.key) { cues = all; last = null }
        }
    }

    /** Has the iPhone match captions to the voices. Returns whether that worked, or null if it wasn't needed or possible. */
    private suspend fun fit(c: Kept): Boolean? {
        if (c.source == "inside") return null
        if (c.sure != null) return c.sure
        val timing = try { JSONObject(Phone.ask("/api/sync/${item.id}/${c.key}", "POST", patience = 300000)) } catch (_: Trouble) { return null }
        val sure = timing.optBoolean("sure")
        list = list.map { if (it.key == c.key) it.copy(sure = sure) else it }
        if (sure) set(shiftKey(c), null)
        if (chosen?.key == c.key && sure) {
            shift = 0.0
            load(c)
            if (abs(timing.optDouble("shift", 0.0)) >= 0.3 || timing.optDouble("scale", 1.0) != 1.0) tell("Captions synced to the voices.")
        }
        return sure
    }

    private suspend fun attach(c: Online): Kept {
        val key = JSONObject(Phone.ask("/api/online/${item.id}/${c.id}", "POST", patience = 60000)).getString("key")
        list = fetchList()
        val kept = list.find { it.key == key } ?: throw Trouble("Those captions didn't arrive. Try another.")
        choose(kept)
        return kept
    }

    private suspend fun forget(c: Kept) {
        try { Phone.ask("/api/captions/${item.id}/${c.key}", "DELETE") } catch (_: Trouble) {}
        list = list.filter { it.key != c.key }
    }

    private class Found(val match: JSONObject?, val captions: List<Online>, val suggestion: String, val season: Int, val episode: Int)
    private suspend fun lookOnline(): Found {
        val o = JSONObject(Phone.ask("/api/online/${item.id}", patience = 60000))
        val all = o.optJSONArray("captions") ?: JSONArray()
        return Found(o.optJSONObject("match"), List(all.length()) { i -> all.getJSONObject(i).let { Online(it.getString("id"), it.optString("lang"), it.optString("release"), it.optBoolean("exact")) } },
            o.optString("suggestion"), o.optInt("season"), o.optInt("episode"))
    }
    private fun titleOf(m: JSONObject) = m.optString("name") + when {
        m.optBoolean("series") -> ", season ${m.optInt("season")} episode ${m.optInt("episode")}"
        m.optString("year").isNotEmpty() -> " (${m.optString("year")})"
        else -> ""
    }

    /** Uses captions the video already has in the preferred language, or attaches the best ones from online. */
    private fun findByItself() {
        search?.cancel()
        search = job {
            try { find() } catch (e: CancellationException) { throw e } finally { search = null; refreshMenu() }
        }
        refreshMenu()
    }

    private suspend fun find() {
        val wanted = preferred
        val language = named(wanted)
        list.find { plain(it.lang) == wanted && !Regex("forced|sign", RegexOption.IGNORE_CASE).containsMatchIn(it.name) }?.let { choose(it, false); fit(it); return }
        tell("Looking for $language captions...")
        val found = lookOnline()
        val match = found.match ?: return tell("Couldn't tell which movie this is. Open captions, then Search online, to pick it.")
        var first: Kept? = null
        var worked = false
        for (c in found.captions.filter { plain(it.lang) == wanted }.take(4)) {
            val kept = try { attach(c) } catch (_: Trouble) { continue }
            if (!worked) tell("$language captions added: ${titleOf(match)}")
            worked = true
            val sure = if (c.exact) true else fit(kept)
            if (chosen?.key != kept.key) return // somebody picked something else meanwhile
            if (sure != false) { first?.let { forget(it) }; return }
            // These don't match the voices, so they're probably for another cut. See if the next ones do better.
            if (first != null) forget(kept) else first = kept
        }
        if (!worked) return tell("No $language captions found for ${titleOf(match)}.")
        if (first != null && chosen?.key != first.key) choose(first)
        tell("Couldn't match the captions to the voices, so the timing may be off. Captions, then Search online, has other versions.")
    }

    // ---- The menu

    private fun refreshMenu() { if (!closed && panel.open && view == 1) menu(true) }
    private fun heading(words: String) = main.text(words, 14, QUIET, Fonts.semi).apply { setPadding(12.dp, 14.dp, 12.dp, 6.dp) }
    private fun words(text: String) = main.text(text, 14, QUIET).apply { setPadding(12.dp, 8.dp, 12.dp, 8.dp) }
    private fun choice(label: String, note: String? = null, on: Boolean = false, value: String? = null, change: ((Int) -> Unit)? = null, press: (() -> Unit)? = null): View = Choice(main, label, note, on, value, change, press)

    fun menu(keep: Boolean = false) {
        view = 1
        val language = named(preferred)
        val rows = arrayListOf(
            choice("Automatic captions", if (search != null) "Looking for $language captions..." else "Finds $language captions for every video", value = if (automatic) "On" else "Off") {
                val on = !automatic
                set("caption-auto", on)
                if (on && chosen == null) { set("caption-${item.id}", null); findByItself() }
                if (!on) { search?.cancel(); search = null }
                menu(true)
            },
            choice("Language", value = language) { languages() },
            heading("For this video"),
            choice("Off", on = chosen == null) { job { search?.cancel(); choose(null); menu(true) } })
        val from = mapOf("inside" to "Built in", "file" to "Next to the video", "added" to "Added from a file")
        for (c in list) rows += choice(label(c), from[c.source] ?: "Found online: ${c.name}", chosen?.key == c.key) {
            if (chosen?.key == c.key && (c.source == "added" || c.source == "found")) return@choice removal(c)
            job { search?.cancel(); choose(c); menu(true); fit(c); refreshMenu() }
        }
        rows += choice("Search online", "Browse every version, in any language") { browse() }
        chosen?.let { c ->
            rows += heading("Look and timing")
            fun restyled(size: Double, box: Boolean) { set("caption-look", JSONObject().put("size", size).put("box", box)); restyle(); menu(true) }
            rows += choice("Size", value = "${Math.round(big * 100)}%", change = { restyled((Math.round(big * 10) + it).coerceIn(6, 20) / 10.0, boxed) })
            rows += choice("Timing", "Left shows them sooner, right later", value = if (shift == 0.0) "On time" else String.format(Locale.US, "%+.1f s", shift), change = {
                shift = Math.round((shift + it * 0.5) * 100) / 100.0
                last = null
                set(shiftKey(c), if (shift == 0.0) null else shift)
                menu(true)
            })
            rows += choice("Dark background", value = if (boxed) "On" else "Off") { restyled(big, !boxed) }
        }
        panel.fill(rows, keep, null)
    }

    private fun removal(c: Kept) {
        view = 2
        panel.fill(listOf(words("${label(c)} are showing."), choice("Keep them") { menu() }, choice("Remove from this video") { job { forget(c); choose(null); menu() } }), false) { menu() }
    }

    private val common = listOf("en", "es", "fr", "de", "it", "pt", "nl", "pl", "ru", "uk", "ar", "he", "tr", "hi", "id", "vi", "th", "zh", "ja", "ko", "sv", "no", "da", "fi", "el", "cs", "hu", "ro")
    private fun languages() {
        view = 3
        val codes = (listOf(preferred) + (common - preferred).sortedBy { named(it) })
        panel.fill(codes.map { code -> choice(named(code), on = code == preferred) { set("caption-language", code); if (automatic) findByItself(); menu() } }, false) { menu() }
    }

    /** Every version online for this video. */
    private fun browse() {
        view = 4
        panel.fill(listOf(choice("‹ Captions") { menu() }, words("Searching...")), false) { menu() }
        job {
            val found = try { lookOnline() } catch (e: Trouble) { if (view == 4) panel.fill(listOf(choice("‹ Captions") { menu() }, words(e.message ?: "")), true) { menu() }; return@job }
            if (view != 4 || !panel.open) return@job
            if (found.match == null) pickTitle(found) else results(found, if (found.captions.any { plain(it.lang) == preferred }) preferred else "", null, "", false)
        }
    }

    private fun results(found: Found, language: String, added: String?, status: String, keep: Boolean) {
        view = 5
        val codes = listOf("") + found.captions.map { plain(it.lang) }.distinct().sortedBy { named(it) }
        val some = found.captions.filter { language.isEmpty() || plain(it.lang) == language }.take(80)
        val rows = arrayListOf(
            choice("‹ Captions") { menu() },
            choice(titleOf(found.match!!), "Not this one? Press to change it") { pickTitle(found) },
            choice("Language", value = if (language.isEmpty()) "All" else named(language), change = { way -> results(found, codes[(codes.indexOf(language) + way + codes.size) % codes.size], added, "", true) }))
        if (status.isNotEmpty()) rows += words(status)
        for (c in some) {
            val note = listOf(if (language.isEmpty()) named(c.lang) else "", if (c.exact) "Made for this exact file" else "").filter { it.isNotEmpty() }.joinToString(", ")
            rows += choice(c.release.ifEmpty { "Unnamed version" }, note, c.id == added) {
                search?.cancel()
                results(found, language, added, "Adding...", true)
                job {
                    val kept = try { attach(c) } catch (e: Trouble) { if (view == 5) results(found, language, added, e.message ?: "", true); return@job }
                    if (view == 5) results(found, language, c.id, "Added.", true)
                    if (!c.exact) fit(kept)
                }
            }
        }
        rows += words(if (some.isEmpty()) "Nobody has shared captions for this one yet." else "From OpenSubtitles. Only the title and a fingerprint of the file are sent.")
        panel.fill(rows, keep) { menu() }
    }

    /** Asks which movie or episode this is. */
    private fun pickTitle(found: Found) {
        view = 6
        val out: () -> Unit = { if (found.match != null) results(found, preferred, null, "", false) else menu() }
        val typed = found.match?.optString("name") ?: found.suggestion.ifEmpty { item.title }
        lateinit var field: android.widget.EditText
        fun show(below: List<View>) = panel.fill(listOf(choice("‹ Back", press = out), heading("Which movie or show is this?"), field) + below, true, out)
        fun look() {
            val name = field.text.toString().trim()
            if (name.isEmpty()) return
            (field.parent as? android.view.ViewGroup)?.removeView(field)
            show(listOf(words("Searching...")))
            job {
                val rows = try {
                    val all = JSONArray(Phone.ask("/api/titles?name=${Phone.part(name)}", patience = 60000))
                    List(all.length()) { all.getJSONObject(it) }.map { m ->
                        choice(m.optString("name"), listOf(if (m.optBoolean("series")) "Show" else "Movie", m.optString("year")).filter { it.isNotEmpty() }.joinToString(", ")) {
                            if (m.optBoolean("series")) pickEpisode(m, found) else use(m)
                        }
                    }.ifEmpty { listOf(words("Nothing found. Check the spelling, or try a shorter title.")) }
                } catch (e: Trouble) { listOf(words(e.message ?: "")) }
                if (view != 6) return@job
                (field.parent as? android.view.ViewGroup)?.removeView(field)
                show(rows)
            }
        }
        field = main.field("Title", action = EditorInfo.IME_ACTION_SEARCH) {
            main.getSystemService(android.view.inputmethod.InputMethodManager::class.java).hideSoftInputFromWindow(field.windowToken, 0)
            look()
        }
        field.setText(typed)
        look()
    }

    private fun pickEpisode(m: JSONObject, found: Found) {
        view = 7
        var season = (found.match?.optInt("season") ?: 0).takeIf { it > 0 } ?: found.season.coerceAtLeast(1)
        var episode = (found.match?.optInt("episode") ?: 0).takeIf { it > 0 } ?: found.episode.coerceAtLeast(1)
        fun show(keep: Boolean) {
            panel.fill(listOf(heading(m.optString("name")),
                choice("Season", value = "$season", change = { season = (season + it).coerceIn(0, 999); show(true) }),
                choice("Episode", value = "$episode", change = { episode = (episode + it).coerceIn(0, 9999); show(true) }),
                choice("Find captions") { use(m.put("season", season).put("episode", episode)) }), keep) { pickTitle(found) }
        }
        show(false)
    }

    private fun use(m: JSONObject) {
        view = 8
        panel.fill(listOf(words("Saving...")), false) { menu() }
        job { Phone.ask("/api/match/${item.id}", json = m); if (view == 8) browse() }
    }
}
