package sanctuary.tv

import android.content.Context
import android.content.res.ColorStateList
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.LinearGradient
import android.graphics.Outline
import android.graphics.Paint
import android.graphics.Path
import android.graphics.Shader
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.text.InputType
import android.text.TextUtils
import android.util.LruCache
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.view.ViewOutlineProvider
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.TextView
import androidx.core.graphics.ColorUtils
import androidx.core.graphics.PathParser
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import java.io.File

// The look of the website, for a TV: the same colours, fonts and gold edges. What's selected glows gold.

const val CARD = 0xFF131218.toInt()
const val RAISED = 0xFF211F2B.toInt()
const val LINE = 0xFF2F2C3A.toInt()
const val TEXT = 0xFFF4F2FA.toInt()
const val QUIET = 0xFFAAA5B8.toInt()
const val ACCENT = 0xFFA98FF7.toInt()
const val ON_ACCENT = 0xFF150C33.toInt()
const val GOLD = 0xFFF0CC85.toInt()
const val BAD = 0xFFFF8A80.toInt()
const val FILL = ViewGroup.LayoutParams.MATCH_PARENT
const val WRAP = ViewGroup.LayoutParams.WRAP_CONTENT

var density = 2f
val Int.dp get() = (this * density).toInt()
fun Int.fade(share: Float) = ColorUtils.setAlphaComponent(this, (share * 255).toInt())

object Fonts {
    lateinit var heading: Typeface
    lateinit var medium: Typeface
    lateinit var semi: Typeface
    fun begin(c: Context) {
        fun font(name: String) = Typeface.createFromAsset(c.assets, "$name.ttf")
        heading = font("BricolageGrotesque-Bold"); medium = font("Figtree-Medium"); semi = font("Figtree-SemiBold")
    }
}

fun Context.text(words: CharSequence, size: Int = 17, colour: Int = TEXT, font: Typeface = Fonts.medium, lines: Int = 0) = TextView(this).apply {
    text = words
    setTextSize(TypedValue.COMPLEX_UNIT_DIP, size.toFloat())
    setTextColor(colour)
    typeface = font
    includeFontPadding = false
    setLineSpacing(0f, 1.15f)
    if (lines > 0) { maxLines = lines; ellipsize = TextUtils.TruncateAt.END }
}
fun Context.heading(words: CharSequence, size: Int, lines: Int = 2) = text(words, size, font = Fonts.heading, lines = lines).apply { letterSpacing = -0.015f }

fun Context.column(vararg views: View?, gap: Int = 0) = stack(LinearLayout.VERTICAL, gap, views)
fun Context.row(vararg views: View?, gap: Int = 0) = stack(LinearLayout.HORIZONTAL, gap, views).apply { gravity = Gravity.CENTER_VERTICAL }
private fun Context.stack(way: Int, gap: Int, views: Array<out View?>) = LinearLayout(this).apply {
    orientation = way
    clipChildren = false
    clipToPadding = false
    for (v in views.filterNotNull()) {
        val p = v.layoutParams as? LinearLayout.LayoutParams ?: LinearLayout.LayoutParams(WRAP, WRAP)
        if (childCount > 0) if (way == LinearLayout.VERTICAL) p.topMargin = gap.dp else p.leftMargin = gap.dp
        addView(v, p)
    }
}
fun <V : View> V.sized(w: Int, h: Int = WRAP, weight: Float = 0f) = apply { layoutParams = LinearLayout.LayoutParams(w, h, weight) }
fun <V : View> V.pad(x: Int, y: Int) = apply { setPadding(x.dp, y.dp, x.dp, y.dp) }
fun box(colour: Int, radius: Int, edge: Int = 0, width: Int = 1) = GradientDrawable().apply {
    setColor(colour); cornerRadius = radius.dp.toFloat(); if (edge != 0) setStroke(maxOf(1, width.dp), edge)
}
fun View.rounded(radius: Int) {
    outlineProvider = object : ViewOutlineProvider() { override fun getOutline(v: View, o: Outline) = o.setRoundRect(0, 0, v.width, v.height, radius.dp.toFloat()) }
    clipToOutline = true
}

/** A gold edge that shines outward, around whatever is selected. */
class Glow {
    private val pen = Paint(Paint.ANTI_ALIAS_FLAG).apply { style = Paint.Style.STROKE }
    fun draw(canvas: Canvas, l: Float, t: Float, r: Float, b: Float, radius: Float) {
        val step = density * 1.6f
        pen.strokeWidth = step + 1
        for (i in 7 downTo 1) {
            pen.color = GOLD.fade(0.2f * (1 - i / 8f) * (1 - i / 8f))
            val out = i * step + density
            canvas.drawRoundRect(l - out, t - out, r + out, b + out, radius + out, radius + out, pen)
        }
        pen.color = GOLD
        pen.strokeWidth = density * 2.4f
        canvas.drawRoundRect(l, t, r, b, radius, radius, pen)
    }
}

class IconView(c: Context, name: String, private val side: Int = 24, colour: Int = TEXT) : View(c) {
    private val pen = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = colour }
    private var path = shape(name)
    private var shown = name
    private fun shape(name: String): Path = PathParser.createPathFromPathData(name).apply { fillType = Path.FillType.EVEN_ODD }
    fun show(name: String) { if (name != shown) { shown = name; path = shape(name); invalidate() } }
    fun tint(colour: Int) { pen.color = colour; invalidate() }
    override fun onMeasure(w: Int, h: Int) = setMeasuredDimension(side.dp, side.dp)
    override fun onDraw(canvas: Canvas) {
        canvas.scale(width / 24f, height / 24f)
        canvas.drawPath(path, pen)
    }
}

/** A button. */
class Pill(c: Context, label: String, icon: String? = null, primary: Boolean = false, press: () -> Unit) : LinearLayout(c) {
    private val glow = Glow()
    private val words = c.text(label, 16, if (primary) ON_ACCENT else TEXT, Fonts.semi, 1)
    init {
        gravity = Gravity.CENTER
        pad(20, 11)
        background = if (primary) box(ACCENT, 99) else box(CARD, 99, LINE)
        if (icon != null) addView(IconView(c, icon, 20, if (primary) ON_ACCENT else TEXT), LayoutParams(WRAP, WRAP).apply { rightMargin = 8.dp })
        addView(words)
        isFocusable = true
        isClickable = true
        setOnClickListener { press() }
        setWillNotDraw(false)
        contentDescription = label
    }
    fun say(label: String) { words.text = label; contentDescription = label }
    override fun onFocusChanged(on: Boolean, way: Int, from: android.graphics.Rect?) {
        super.onFocusChanged(on, way, from)
        animate().scaleX(if (on) 1.05f else 1f).scaleY(if (on) 1.05f else 1f).setDuration(120)
        invalidate()
    }
    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        if (isFocused) glow.draw(canvas, 0f, 0f, width.toFloat(), height.toFloat(), height / 2f)
    }
}

/** A round icon button, for the player. */
class Round(c: Context, icon: String, label: String, big: Boolean = false, press: () -> Unit) : FrameLayout(c) {
    val icon = IconView(c, icon, if (big) 34 else 27)
    private val side = if (big) 64 else 52
    init {
        addView(this.icon, LayoutParams(WRAP, WRAP, Gravity.CENTER))
        layoutParams = LinearLayout.LayoutParams(side.dp, side.dp)
        isFocusable = true
        isClickable = true
        contentDescription = label
        setOnClickListener { press() }
        setWillNotDraw(false)
    }
    private val glow = Glow()
    override fun onFocusChanged(on: Boolean, way: Int, from: android.graphics.Rect?) {
        super.onFocusChanged(on, way, from)
        background = if (on) box(0x33FFFFFF, 99) else null
        invalidate()
    }
    override fun onDraw(canvas: Canvas) {
        if (isFocused) glow.draw(canvas, 0f, 0f, width.toFloat(), height.toFloat(), height / 2f)
    }
}

fun Context.field(hint: String, secret: Boolean = false, action: Int, done: (() -> Unit)? = null) = EditText(this).apply {
    this.hint = hint
    setHintTextColor(QUIET.fade(0.7f))
    setTextColor(TEXT)
    setTextSize(TypedValue.COMPLEX_UNIT_DIP, 17f)
    inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS or if (secret) InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD else 0
    typeface = Fonts.medium
    isSingleLine = true
    imeOptions = action or android.view.inputmethod.EditorInfo.IME_FLAG_NO_EXTRACT_UI
    pad(16, 12)
    background = box(CARD, 12, LINE)
    backgroundTintList = null as ColorStateList?
    setOnFocusChangeListener { _, on -> background = if (on) box(RAISED, 12, GOLD, 2) else box(CARD, 12, LINE) }
    setOnKeyListener { _, code, event -> // up and down leave the box, instead of moving around in its one line
        val by = when (code) { android.view.KeyEvent.KEYCODE_DPAD_UP -> -1; android.view.KeyEvent.KEYCODE_DPAD_DOWN -> 1; else -> 0 }
        if (by != 0 && event.action == android.view.KeyEvent.ACTION_DOWN) neighbour(by)?.requestFocus()
        by != 0
    }
    setOnEditorActionListener { _, _, event -> if (done != null && (event == null || event.action == android.view.KeyEvent.ACTION_DOWN)) { done(); true } else false }
}

/** What comes before (-1) or after (1) this on the screen. */
fun View.neighbour(by: Int): View? = rootView.getFocusables(View.FOCUS_FORWARD).let { all -> all.getOrNull(all.indexOf(this) + by) }

/** The colours a video without a cover gets. The same ones as on the website. */
fun colours(item: Item): GradientDrawable {
    var hue = 0
    var i = 0
    while (i < item.file.length) { val p = item.file.codePointAt(i); hue = (hue * 31 + p) % 360; i += Character.charCount(p) }
    return GradientDrawable(GradientDrawable.Orientation.TL_BR, intArrayOf(ColorUtils.HSLToColor(floatArrayOf(hue.toFloat(), .42f, .32f)), ColorUtils.HSLToColor(floatArrayOf((hue + 50) % 360f, .48f, .11f))))
}

/** Cover pictures, kept on the TV for a day because the phone's upload is slow. */
object Covers {
    private val memory = object : LruCache<String, Bitmap>(24 * 1024 * 1024) { override fun sizeOf(k: String, b: Bitmap) = b.byteCount }
    private val two = Semaphore(3)
    lateinit var folder: File
    lateinit var scope: CoroutineScope

    fun into(view: ImageView, item: Item) {
        view.tag = item.id
        val ready = if (item.art) memory[item.id] else null
        view.setImageBitmap(ready)
        if (!item.art || ready != null) return
        scope.launch {
            val picture = withContext(Dispatchers.IO) { two.withPermit { if (view.tag == item.id) load(item.id) else null } } ?: return@launch
            memory.put(item.id, picture)
            if (view.tag == item.id) view.setImageBitmap(picture)
        }
    }

    private fun load(id: String): Bitmap? = runCatching {
        val file = File(folder, "$id.jpg")
        if (!file.exists() || System.currentTimeMillis() - file.lastModified() > 86_400_000) {
            val data = Phone.fetch("/art/$id")
            folder.mkdirs()
            val part = File.createTempFile("art", null, folder)
            part.writeBytes(data)
            part.renameTo(file)
        }
        val size = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.path, size)
        BitmapFactory.decodeFile(file.path, BitmapFactory.Options().apply {
            inSampleSize = generateSequence(1) { it * 2 }.first { size.outWidth / (it * 2) < 960 }
            inPreferredConfig = Bitmap.Config.RGB_565
        })
    }.getOrNull()
}

/** Darkens a picture so that words on it can be read. */
class Shade(c: Context, private val fromLeft: Boolean, private val below: Int = Color.BLACK) : View(c) {
    private val a = Paint()
    private val b = Paint()
    override fun onSizeChanged(w: Int, h: Int, ow: Int, oh: Int) {
        a.shader = LinearGradient(0f, 0f, w.toFloat(), 0f, intArrayOf(0xC8000000.toInt(), 0x40000000, 0), floatArrayOf(0f, .6f, 1f), Shader.TileMode.CLAMP)
        b.shader = LinearGradient(0f, h.toFloat(), 0f, h * .4f, below.fade(if (fromLeft) .7f else 1f), below.fade(0f), Shader.TileMode.CLAMP)
    }
    override fun onDraw(canvas: Canvas) {
        if (fromLeft) canvas.drawPaint(a)
        canvas.drawPaint(b)
    }
}

/** 3.2 GB */
fun size(bytes: Long): String = when {
    bytes >= 1e9 -> String.format(java.util.Locale.US, "%.1f GB", bytes / 1e9)
    bytes >= 1e6 -> "${Math.round(bytes / 1e6)} MB"
    else -> "${maxOf(1, Math.round(bytes / 1e3))} KB"
}
/** 1 hr 20 min */
fun spoken(seconds: Double): String {
    val minutes = maxOf(1, Math.round(seconds / 60).toInt())
    return if (minutes < 60) "$minutes min" else "${minutes / 60} hr" + if (minutes % 60 > 0) " ${minutes % 60} min" else ""
}
/** 1:02:03 */
fun clock(ms: Long): String {
    val s = maxOf(0, ms / 1000)
    return if (s >= 3600) "%d:%02d:%02d".format(s / 3600, s / 60 % 60, s % 60) else "%d:%02d".format(s / 60, s % 60)
}
