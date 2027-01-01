package sanctuary.tv

import android.view.Gravity
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.FrameLayout
import android.widget.ImageView
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject

/** One video: play it, start over, rename it. */
class DetailsScreen(main: Main, private val home: HomeScreen, private val item: Item) : Screen(main) {
    private val captions = main.text("Checking...", 15)
    private val title = main.heading(item.title, 32)
    private val at = home.positions[item.id]
    private val play = Pill(main, if (at != null) "Resume, ${spoken(at.duration - at.at)} left" else "Play", Icons.play, true) { leave { home.watch(item) } }

    override val view: View = FrameLayout(main).apply {
        setBackgroundColor(0xC0000000.toInt())
        val picture = FrameLayout(main).apply {
            val art = ImageView(main).apply { scaleType = ImageView.ScaleType.CENTER_CROP; background = colours(item) }
            Covers.into(art, item)
            addView(art, FrameLayout.LayoutParams(FILL, FILL))
            addView(Shade(main, false, CARD), FrameLayout.LayoutParams(FILL, FILL))
        }
        val again = if (at != null) Pill(main, "Start over") { leave { home.watch(item, true) } } else null
        val tag = if (item.lightened) main.text("Lightened", 12, GOLD, Fonts.semi).apply { background = box(GOLD.fade(.1f), 99, GOLD.fade(.45f)); pad(10, 3) } else null
        fun label(words: String) = main.text(words, 15, QUIET).sized(80.dp)
        val body = main.column(title, main.row(play, again, Pill(main, "Rename") { rename() }, Pill(main, "Close") { main.close(this@DetailsScreen) }, gap = 12),
            main.row(label("File"), main.text("${item.file.substringAfterLast('/')}, ${size(if (item.small > 0) item.small else item.size)}", 15, lines = 1).apply { maxWidth = 440.dp }, tag, gap = 10),
            main.row(label("Captions"), captions, gap = 10), gap = 14).apply { setPadding(30.dp, 0, 30.dp, 26.dp) }
        val card = main.column(picture.sized(FILL, 210.dp), body.sized(FILL)).apply {
            background = box(CARD, 22)
            foreground = box(0, 22, GOLD.fade(.3f))
            rounded(22)
        }
        addView(card, FrameLayout.LayoutParams(680.dp, WRAP, Gravity.CENTER))
    }

    override fun opened() {
        play.requestFocus()
        main.scope.launch {
            val count = try { JSONArray(Phone.ask("/api/captions/${item.id}", patience = 60000)).length() } catch (_: Trouble) { 0 }
            captions.text = if (count > 0) "$count available" else "None yet. The player can find some online."
        }
    }

    private fun leave(then: () -> Unit) { main.close(this, false); then() }
    private fun rename() = main.open(RenameScreen(main, item) { main.close(this); home.refresh() })
}

private class RenameScreen(main: Main, private val item: Item, private val done: () -> Unit) : Screen(main) {
    private val words = main.field("Title", action = EditorInfo.IME_ACTION_DONE) { save() }.apply { setText(item.title); setSelection(text.length) }
    private val message = main.text("Leave it empty to go back to the file's own name.", 15, QUIET)
    override val view: View = FrameLayout(main).apply {
        setBackgroundColor(0xE0000000.toInt())
        val card = main.column(main.heading("Rename", 28), words.sized(FILL), message, main.row(Pill(main, "Save", primary = true) { save() }, Pill(main, "Cancel") { main.close(this@RenameScreen) }, gap = 12), gap = 16)
        card.background = box(CARD, 22, GOLD.fade(.3f))
        addView(card.pad(28, 26), FrameLayout.LayoutParams(480.dp, WRAP, Gravity.CENTER_HORIZONTAL).apply { topMargin = 70.dp })
    }
    override fun opened() { words.requestFocus() }
    private fun save() {
        main.scope.launch {
            try {
                Phone.ask("/api/rename/${item.id}", json = JSONObject().put("title", words.text.toString()))
                main.close(this@RenameScreen)
                done()
            } catch (e: Trouble) { message.setTextColor(BAD); message.text = e.message }
        }
    }
}
