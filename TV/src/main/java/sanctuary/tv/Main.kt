package sanctuary.tv

import android.app.Activity
import android.os.Bundle
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.widget.FrameLayout
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineExceptionHandler
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.cancel
import kotlinx.coroutines.plus
import java.io.File

/** Something that fills the TV. Screens lie on top of each other, and Back takes the top one away. */
abstract class Screen(val main: Main) {
    abstract val view: View
    private var selected: View? = null
    open fun opened() {}
    open fun closed() {}
    /** Returns true if Back did something here. */
    open fun back() = false
    open fun key(event: KeyEvent) = false
    /** Another screen went away and this one is on top again. */
    open fun returned() {}
    /** Selects what was selected before something covered this screen. */
    fun reselect() { if (selected?.isAttachedToWindow != true || selected?.requestFocus() != true) view.requestFocus() }

    fun cover(on: Boolean) {
        if (on) selected = view.findFocus()
        (view as? ViewGroup)?.descendantFocusability = if (on) ViewGroup.FOCUS_BLOCK_DESCENDANTS else ViewGroup.FOCUS_AFTER_DESCENDANTS
    }
}

class Main : Activity() {
    val scope: CoroutineScope = MainScope() + CoroutineExceptionHandler { _, e -> Diary.note("Skipped: $e", false) } // one failed extra shouldn't end the movie
    private lateinit var root: FrameLayout
    private val screens = ArrayList<Screen>()
    private var backDown = false
    lateinit var home: HomeScreen
        private set

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        System.setProperty("http.maxConnections", "8") // keep them open, since each new one takes a few trips to the phone
        Diary.begin(this)
        density = resources.displayMetrics.density
        Fonts.begin(this)
        Phone.begin(this)
        Covers.scope = scope
        Covers.folder = File(cacheDir, "covers")
        root = FrameLayout(this)
        setContentView(root)
        start()
        Diary.accident?.let { open(AccidentScreen(this, it)) }
    }

    fun start() {
        while (screens.isNotEmpty()) close(screens.last(), false)
        if (Phone.known) { home = HomeScreen(this); open(home) } else open(ConnectScreen(this))
    }

    fun signedOut() { Phone.forget(); start() }

    fun open(screen: Screen) {
        screens.lastOrNull()?.cover(true)
        screens.add(screen)
        root.addView(screen.view, FrameLayout.LayoutParams(FILL, FILL))
        screen.view.requestFocus()
        screen.opened()
    }

    fun close(screen: Screen, tell: Boolean = true) {
        if (!screens.remove(screen)) return
        val below = screens.lastOrNull()
        below?.cover(false)
        below?.reselect()
        if (tell) below?.returned()
        root.removeView(screen.view)
        screen.closed()
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val top = screens.lastOrNull() ?: return super.dispatchKeyEvent(event)
        if (event.keyCode == KeyEvent.KEYCODE_BACK) {
            // The keyboard takes the press to close itself, but may leave the release for the app.
            val pressed = backDown
            backDown = event.action == KeyEvent.ACTION_DOWN
            if (event.action == KeyEvent.ACTION_UP && pressed && !event.isCanceled) {
                if (!top.back()) if (screens.size > 1) close(top) else finish()
            }
            return true
        }
        return top.key(event) || super.dispatchKeyEvent(event)
    }

    override fun onStart() {
        super.onStart()
        (screens.lastOrNull() as? HomeScreen)?.refresh()
    }

    override fun onStop() {
        super.onStop()
        screens.filterIsInstance<PlayerScreen>().forEach { close(it) } // saves the place. It's first under Keep watching.
    }

    override fun onDestroy() {
        while (screens.isNotEmpty()) close(screens.last(), false)
        scope.cancel()
        super.onDestroy()
    }
}
