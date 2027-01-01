package sanctuary.tv

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Rect
import android.text.Editable
import android.text.TextWatcher
import android.view.Gravity
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.view.inputmethod.InputMethodManager
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import androidx.recyclerview.widget.DiffUtil
import androidx.recyclerview.widget.GridLayoutManager
import androidx.recyclerview.widget.LinearLayoutManager
import androidx.recyclerview.widget.ListAdapter
import androidx.recyclerview.widget.RecyclerView
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private const val SIDE = 48 // TVs may cut off the edges
private const val ACROSS = 4

private sealed class Part(val key: String) {
    data class Hero(val item: Item, val at: Position?) : Part("hero")
    data class Title(val words: String) : Part("title $words")
    data class Strip(val name: String, val tiles: List<Tile>) : Part("strip $name")
    data class Tile(val item: Item, val at: Position?) : Part("tile ${item.id}")
    data class Song(val item: Item) : Part("song ${item.id}")
    data class Words(val title: String, val words: String) : Part("words")
}

/** The library: sign out, search, shelves. */
class HomeScreen(main: Main) : Screen(main) {
    var items = listOf<Item>(); private set
    var positions = mapOf<String, Position>(); private set
    private var loaded = false
    private var introduced = false
    private var loading: Job? = null

    private val search = main.field("Search", action = EditorInfo.IME_ACTION_SEARCH) { leaveSearch() }
    private val offTitle = main.heading("", 36).apply { gravity = Gravity.CENTER }
    private val offWords = main.text("", 18, QUIET).apply { gravity = Gravity.CENTER }
    private val again = Pill(main, "Check again", primary = true) { refresh() }
    /** Takes the place of the shelves while the server is off. */
    private val off = main.column(ImageView(main).apply { setImageResource(R.drawable.icon); rounded(20) }.sized(92.dp, 92.dp), offTitle, offWords.sized(520.dp), again, gap = 18).apply {
        gravity = Gravity.CENTER; pad(0, 20); visibility = View.GONE
    }
    private val update = Pill(main, "Update") { install() }.apply { visibility = View.GONE }
    private val adapter = Shelves()
    private val shelves = RecyclerView(main).apply {
        layoutManager = object : GridLayoutManager(main, ACROSS) {
            // Scrolling up to a row also shows the title above it.
            override fun requestChildRectangleOnScreen(parent: RecyclerView, child: View, rect: Rect, now: Boolean, visible: Boolean): Boolean {
                rect.top -= 62.dp
                rect.bottom += 10.dp
                return super.requestChildRectangleOnScreen(parent, child, rect, now, visible)
            }
        }.apply {
            spanSizeLookup = object : GridLayoutManager.SpanSizeLookup() {
                override fun getSpanSize(p: Int) = if (this@HomeScreen.adapter.currentList.getOrNull(p) is Part.Tile) 1 else ACROSS
            }
        }
        adapter = this@HomeScreen.adapter
        itemAnimator = null
        clipToPadding = false
        clipChildren = false
        setPadding((SIDE - 8).dp, 6.dp, (SIDE - 8).dp, 40.dp)
        isFocusable = false
    }
    private val waiting = android.widget.ProgressBar(main)

    override val view: View = FrameLayout(main).apply {
        setBackgroundColor(Color.BLACK)
        val title = main.row(ImageView(main).apply { setImageResource(R.drawable.icon); rounded(8) }.sized(32.dp, 32.dp), main.heading("Sanctuary", 25), gap = 10)
        val header = main.row(title, View(main).sized(0, 1, 1f), search.sized(230.dp), update, Pill(main, "Sign out") { main.signedOut() }, gap = 12).apply {
            pad(SIDE, 12); setBackgroundColor(Color.BLACK); elevation = 4f
        }
        addView(main.column(header.sized(FILL), shelves.sized(FILL, 0, 1f)), FrameLayout.LayoutParams(FILL, FILL))
        addView(off, FrameLayout.LayoutParams(FILL, WRAP, Gravity.CENTER))
        addView(waiting, FrameLayout.LayoutParams(54.dp, 54.dp, Gravity.CENTER))
    }

    init {
        search.setOnKeyListener { _, code, event ->
            if (code == KeyEvent.KEYCODE_DPAD_DOWN && event.action == KeyEvent.ACTION_DOWN) leaveSearch()
            val right = code == KeyEvent.KEYCODE_DPAD_RIGHT && search.selectionEnd >= search.length()
            if (right && event.action == KeyEvent.ACTION_DOWN) search.neighbour(1)?.requestFocus()
            right || code == KeyEvent.KEYCODE_DPAD_DOWN || code == KeyEvent.KEYCODE_DPAD_UP
        }
        search.addTextChangedListener(object : TextWatcher {
            override fun beforeTextChanged(s: CharSequence?, a: Int, b: Int, c: Int) {}
            override fun onTextChanged(s: CharSequence?, a: Int, b: Int, c: Int) = draw { shelves.scrollToPosition(0) }
            override fun afterTextChanged(s: Editable?) {}
        })
    }

    override fun opened() {
        refresh()
        main.scope.launch { if (Updater.waiting()) update.visibility = View.VISIBLE }
    }
    override fun closed() { loading?.cancel() }
    override fun returned() { super.returned(); refresh() }

    override fun back(): Boolean {
        if (search.text.isNotEmpty()) { search.setText(""); return true }
        if (shelves.computeVerticalScrollOffset() > 0) { toTop(); return true }
        return false
    }

    private fun toTop() {
        shelves.scrollToPosition(0)
        shelves.post { (shelves.findViewHolderForAdapterPosition(0)?.itemView ?: search).requestFocus() }
    }

    private fun leaveSearch() {
        main.getSystemService(InputMethodManager::class.java).hideSoftInputFromWindow(search.windowToken, 0)
        if (off.visibility == View.VISIBLE) again.requestFocus() else shelves.requestFocus()
    }

    fun refresh() {
        loading?.cancel()
        loading = main.scope.launch {
            while (true) {
                try {
                    val (list, places) = Phone.library()
                    items = list; positions = places
                    val first = !loaded
                    loaded = true
                    waiting.visibility = View.GONE
                    val wasOff = off.visibility == View.VISIBLE
                    shelves.visibility = View.VISIBLE
                    off.visibility = View.GONE
                    draw { if ((first || wasOff) && view.findFocus().let { it == null || it === search }) toTop() }
                    if (!introduced) { introduced = true; try { Phone.introduce() } catch (_: Trouble) { introduced = false } }
                    return@launch
                } catch (e: Trouble) {
                    if (e.status == 401) return@launch main.signedOut()
                    waiting.visibility = View.GONE
                    turnedOff()
                }
                delay(5000) // it connects by itself as soon as the iPhone is back
            }
        }
    }

    private fun turnedOff() {
        val online = main.getSystemService(android.net.ConnectivityManager::class.java).activeNetwork != null
        offTitle.text = if (online) "Start the server" else "This TV is offline"
        offWords.text = if (online) "Open Sanctuary on your iPhone and turn it on. Your library shows up here by itself." else "Connect it to the internet in the TV's settings. Your library shows up here by itself."
        if (off.visibility == View.VISIBLE) return
        off.visibility = View.VISIBLE
        if (!search.hasFocus() || !loaded) again.requestFocus()
        shelves.visibility = View.GONE
    }

    private fun install() {
        update.say("Downloading...")
        main.scope.launch {
            try { Updater.install(main); update.say("Update") } catch (e: Trouble) { update.say("Update failed") }
        }
    }

    private fun draw(then: (() -> Unit)? = null) {
        if (!loaded) return
        val find = search.text.trim().toString().lowercase()
        val match = items.filter { find.isEmpty() || "${it.title} ${it.file}".lowercase().contains(find) }
        val videos = match.filter { it.video }
        val lately = videos.sortedByDescending { it.added }
        val started = videos.filter { it.id in positions }.sortedByDescending { positions[it.id]!!.since }
        fun tile(i: Item) = Part.Tile(i, positions[i.id])
        val parts = ArrayList<Part>()
        if (find.isEmpty()) {
            (started.firstOrNull() ?: lately.firstOrNull())?.let { parts += Part.Hero(it, positions[it.id]) }
            if (started.isNotEmpty()) { parts += Part.Title("Keep watching"); parts += Part.Strip("started", started.map(::tile)) }
            if (videos.size > 8) { parts += Part.Title("Just added"); parts += Part.Strip("added", lately.take(12).map(::tile)) }
        }
        for (folder in videos.map { it.folder }.distinct().sorted()) {
            parts += Part.Title(folder.substringAfterLast('/').ifEmpty { "Videos" })
            videos.filter { it.folder == folder }.mapTo(parts, ::tile)
        }
        val songs = match.filter { !it.video }
        if (songs.isNotEmpty()) { parts += Part.Title("Music"); songs.mapTo(parts) { Part.Song(it) } }
        if (match.isEmpty()) parts += if (find.isEmpty()) Part.Words("Nothing here yet", "Open Sanctuary on your iPhone and tap Media +. Then come back here.") else Part.Words("Nothing found", "Try a different word.")
        adapter.submitList(parts) { then?.invoke() }
    }

    fun watch(item: Item, startOver: Boolean = false) = main.open(PlayerScreen(main, listOf(item), 0, if (startOver) 0.0 else positions[item.id]?.at ?: 0.0))
    private fun listen(item: Item) = items.filter { !it.video }.let { songs -> main.open(PlayerScreen(main, songs, songs.indexOfFirst { it.id == item.id }, 0.0)) }
    private fun details(item: Item) = main.open(DetailsScreen(main, this, item))

    // ---- Shelves

    private class Holder(view: View) : RecyclerView.ViewHolder(view)

    private object Same : DiffUtil.ItemCallback<Part>() {
        override fun areItemsTheSame(a: Part, b: Part) = a.key == b.key
        override fun areContentsTheSame(a: Part, b: Part) = a == b
    }

    private inner class Shelves : ListAdapter<Part, Holder>(Same) {
        override fun getItemViewType(p: Int) = when (getItem(p)) {
            is Part.Hero -> 0; is Part.Title -> 1; is Part.Strip -> 2; is Part.Tile -> 3; is Part.Song -> 4; is Part.Words -> 5
        }
        override fun onCreateViewHolder(parent: ViewGroup, type: Int) = Holder(when (type) {
            0 -> HeroView(main)
            1 -> main.heading("", 24, 1).apply { setPadding(8.dp, 20.dp, 8.dp, 8.dp) }
            2 -> StripView(main)
            3 -> TileView(main).apply { layoutParams = ViewGroup.MarginLayoutParams(FILL, WRAP).apply { setMargins(8.dp, 8.dp, 8.dp, 8.dp) } }
            4 -> SongView(main)
            else -> main.column(main.heading("", 28), main.text("", 17, QUIET), gap = 10).apply { setPadding(8.dp, 40.dp, 8.dp, 8.dp) }
        })
        override fun onBindViewHolder(h: Holder, p: Int) {
            when (val part = getItem(p)) {
                is Part.Hero -> (h.itemView as HeroView).show(part)
                is Part.Title -> (h.itemView as android.widget.TextView).text = part.words
                is Part.Strip -> (h.itemView as StripView).tiles.submitList(part.tiles)
                is Part.Tile -> (h.itemView as TileView).show(part)
                is Part.Song -> (h.itemView as SongView).show(part.item)
                is Part.Words -> (h.itemView as LinearLayout).let { (it.getChildAt(0) as android.widget.TextView).text = part.title; (it.getChildAt(1) as android.widget.TextView).text = part.words }
            }
        }
    }

    private inner class HeroView(c: Context) : FrameLayout(c) {
        private val picture = ImageView(c).apply { scaleType = ImageView.ScaleType.CENTER_CROP }
        private val name = c.heading("", 38)
        private val about = c.text("", 15, QUIET)
        private var item: Item? = null
        private val play = Pill(c, "Play", Icons.play, true) { item?.let { watch(it) } }
        init {
            layoutParams = ViewGroup.MarginLayoutParams(FILL, 264.dp).apply { setMargins(8.dp, 4.dp, 8.dp, 4.dp) }
            clipChildren = false
            val art = FrameLayout(c).apply {
                rounded(22)
                addView(picture, LayoutParams(FILL, FILL))
                addView(Shade(c, true), LayoutParams(FILL, FILL))
                foreground = box(0, 22, GOLD.fade(.45f))
            }
            addView(art, LayoutParams(FILL, FILL))
            addView(c.column(name, about, c.row(play, Pill(c, "Details") { item?.let { details(it) } }, gap = 12), gap = 12), LayoutParams(520.dp, WRAP, Gravity.BOTTOM).apply { setMargins(30.dp, 0, 0, 26.dp) })
            descendantFocusability = FOCUS_AFTER_DESCENDANTS
        }
        fun show(part: Part.Hero) {
            item = part.item
            picture.background = colours(part.item)
            Covers.into(picture, part.item)
            name.text = part.item.title
            about.text = part.at?.takeIf { it.duration > 0 }?.let { "${spoken(it.duration - it.at)} left" } ?: part.item.about()
            play.say(if (part.at != null) "Resume" else "Play")
        }
        override fun requestChildFocus(child: View?, focused: View?) {
            super.requestChildFocus(child, focused)
            shelves.post { shelves.smoothScrollToPosition(0) } // show all of it, not just the buttons
        }
    }

    private inner class StripView(c: Context) : RecyclerView(c) {
        val tiles = object : ListAdapter<Part, Holder>(Same) {
            override fun onCreateViewHolder(parent: ViewGroup, type: Int) = Holder(TileView(main).apply { layoutParams = MarginLayoutParams(214.dp, WRAP).apply { setMargins(8.dp, 8.dp, 8.dp, 8.dp) } })
            override fun onBindViewHolder(h: Holder, p: Int) = (h.itemView as TileView).show(getItem(p) as Part.Tile)
        }
        init {
            layoutParams = MarginLayoutParams(FILL, WRAP)
            layoutManager = LinearLayoutManager(c, HORIZONTAL, false)
            adapter = tiles
            itemAnimator = null
            clipToPadding = false
            clipChildren = false
            isFocusable = false
        }
        // Left and right stay in the strip.
        override fun focusSearch(from: View?, way: Int): View? {
            val next = super.focusSearch(from, way)
            return if ((way == FOCUS_LEFT || way == FOCUS_RIGHT) && (next == null || findContainingItemView(next) == null)) from else next
        }
    }

    private inner class TileView(c: Context) : LinearLayout(c) {
        private val picture = ImageView(c).apply { scaleType = ImageView.ScaleType.CENTER_CROP }
        private val letter = c.text("", 48, 0xB0FFFFFF.toInt(), Fonts.heading)
        private val done = View(c).apply { background = box(ACCENT, 3) }
        private val line = LinearLayout(c).apply { background = box(0x50FFFFFF, 3); rounded(3); addView(done, LayoutParams(0, FILL, 0f)); addView(View(c), LayoutParams(0, FILL, 1f)) }
        private val cover = object : FrameLayout(c) {
            override fun onMeasure(w: Int, h: Int) = super.onMeasure(w, MeasureSpec.makeMeasureSpec(MeasureSpec.getSize(w) * 9 / 16, MeasureSpec.EXACTLY))
        }.apply {
            rounded(14)
            addView(picture, FrameLayout.LayoutParams(FILL, FILL))
            addView(letter, FrameLayout.LayoutParams(WRAP, WRAP, Gravity.CENTER))
            addView(line, FrameLayout.LayoutParams(FILL, 5.dp, Gravity.BOTTOM).apply { setMargins(10.dp, 0, 10.dp, 10.dp) })
            foreground = box(0, 14, GOLD.fade(.25f))
        }
        private val name = c.text("", 16, font = Fonts.semi, lines = 1)
        private val about = c.text("", 13, QUIET, lines = 1)
        private val glow = Glow()
        private var item: Item? = null
        init {
            orientation = VERTICAL
            clipChildren = false
            addView(cover, LayoutParams(FILL, WRAP))
            addView(name, LayoutParams(FILL, WRAP).apply { topMargin = 9.dp })
            addView(about, LayoutParams(FILL, WRAP).apply { topMargin = 2.dp })
            isFocusable = true
            isClickable = true
            setWillNotDraw(false)
            setOnClickListener { item?.let { details(it) } }
        }
        fun show(part: Part.Tile) {
            item = part.item
            picture.background = colours(part.item)
            letter.text = if (part.item.art) "" else String(Character.toChars(part.item.title.codePointAt(0))).uppercase()
            Covers.into(picture, part.item)
            name.text = part.item.title
            val at = part.at?.takeIf { it.duration > 0 }
            about.text = if (at != null) "${spoken(at.duration - at.at)} left" else part.item.about()
            line.visibility = if (at != null) VISIBLE else GONE
            if (at != null) {
                val share = (at.at / at.duration).toFloat().coerceIn(0f, 1f)
                (done.layoutParams as LayoutParams).weight = share
                (line.getChildAt(1).layoutParams as LayoutParams).weight = 1 - share
                line.requestLayout()
            }
            contentDescription = "${part.item.title}, ${about.text}"
        }
        override fun onFocusChanged(on: Boolean, way: Int, from: Rect?) {
            super.onFocusChanged(on, way, from)
            animate().scaleX(if (on) 1.05f else 1f).scaleY(if (on) 1.05f else 1f).setDuration(140)
            invalidate()
        }
        override fun onDraw(canvas: Canvas) {
            if (isFocused) glow.draw(canvas, -density, -density, cover.width + density, cover.height + density, 15 * density)
        }
    }

    private inner class SongView(c: Context) : LinearLayout(c) {
        private val name = c.text("", 17, lines = 1)
        private var item: Item? = null
        init {
            layoutParams = MarginLayoutParams(FILL, WRAP).apply { setMargins(8.dp, 2.dp, 8.dp, 2.dp) }
            pad(16, 13)
            addView(name)
            isFocusable = true
            isClickable = true
            setOnClickListener { item?.let { listen(it) } }
        }
        fun show(it: Item) { item = it; name.text = it.title; contentDescription = it.title }
        override fun onFocusChanged(on: Boolean, way: Int, from: Rect?) {
            super.onFocusChanged(on, way, from)
            background = if (on) box(RAISED, 12, GOLD, 2) else null
        }
    }

    override fun key(event: KeyEvent): Boolean {
        if (event.keyCode == KeyEvent.KEYCODE_MENU && event.action == KeyEvent.ACTION_UP) { refresh(); return true }
        return false
    }
}

fun Item.about() = "${ext.uppercase()}, ${size(if (small > 0) small else size)}"
