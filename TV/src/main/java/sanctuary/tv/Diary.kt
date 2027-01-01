package sanctuary.tv

import android.content.Context
import android.os.Build
import android.util.Log
import android.view.Gravity
import android.view.View
import android.widget.FrameLayout
import java.io.File

/**
 * A few lines about what the app was doing, kept on the TV. If it closes by accident, it shows them the next time, since
 * there's no other way to find out what went wrong on a TV.
 */
object Diary {
    private lateinit var file: File
    private val lines = ArrayDeque<String>()
    /** What was going on when the app last closed by accident. */
    var accident: String? = null; private set

    fun begin(c: Context) {
        file = File(c.filesDir, "diary.txt")
        accident = runCatching { file.readText() }.getOrNull()?.takeIf { it.isNotBlank() }
        file.delete()
        val usual = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler { t, e ->
            note(generateSequence(e) { it.cause }.take(3).joinToString("\n") { x -> "$x\n" + x.stackTrace.take(7).joinToString("\n") { "  ${it.className.substringAfterLast('.')}.${it.methodName}:${it.lineNumber}" } }, true)
            usual?.uncaughtException(t, e)
        }
    }

    /** While a video is open, every line is saved right away, because some crashes give no warning. */
    @Synchronized fun note(line: String, save: Boolean = true) {
        Log.i("Sanctuary", line)
        lines.add(line)
        while (lines.size > 14) lines.removeFirst()
        if (save) runCatching { file.writeText("${Build.MODEL}, Android ${Build.VERSION.RELEASE}, build ${BuildConfig.VERSION_CODE}\n" + lines.joinToString("\n")) }
    }

    /** All went well. */
    @Synchronized fun clear() { lines.clear(); runCatching { file.delete() } }
    fun told() { accident = null }
}

class AccidentScreen(main: Main, what: String) : Screen(main) {
    override val view: View = FrameLayout(main).apply {
        setBackgroundColor(0xF0000000.toInt())
        addView(main.column(main.heading("Sanctuary closed by accident", 30), main.text("Take a photo of this and send it to Claude. It says what went wrong.", 17, QUIET),
            main.text(what, 12, TEXT).apply { background = box(CARD, 12, LINE); pad(16, 12); maxLines = 24 }.sized(FILL),
            Pill(main, "Continue", primary = true) { main.close(this@AccidentScreen) }, gap = 14), FrameLayout.LayoutParams(760.dp, WRAP, Gravity.CENTER))
        clipChildren = false
    }
    override fun opened() = Diary.told()
}
