package sanctuary.tv

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.drawable.GradientDrawable
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.view.Gravity
import android.view.KeyEvent
import android.view.SurfaceView
import android.view.View
import android.view.WindowManager
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.ProgressBar
import androidx.annotation.OptIn
import androidx.media3.common.AudioAttributes
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.Tracks
import androidx.media3.common.VideoSize
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.BaseDataSource
import androidx.media3.datasource.DataSource
import androidx.media3.datasource.DataSourceException
import androidx.media3.datasource.DataSpec as Spec
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.DefaultRenderersFactory
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.SeekParameters
import androidx.media3.exoplayer.source.ProgressiveMediaSource
import androidx.media3.extractor.DefaultExtractorsFactory
import androidx.media3.extractor.Extractor
import androidx.media3.extractor.ExtractorInput
import androidx.media3.extractor.ExtractorOutput
import androidx.media3.extractor.ExtractorsFactory
import androidx.media3.extractor.PositionHolder
import androidx.media3.extractor.SeekMap
import androidx.media3.extractor.SeekPoint
import androidx.media3.extractor.mkv.MatroskaExtractor
import kotlinx.coroutines.launch
import org.json.JSONObject
import kotlin.math.abs

/**
 * Plays videos and songs. The remote works like this: with the controls hidden, left and right jump, and anything else
 * only brings the controls up. Pausing takes the play button, on the screen or on the remote.
 */
@OptIn(UnstableApi::class)
class PlayerScreen(main: Main, private val list: List<Item>, private var index: Int, private var from: Double) : Screen(main) {
    private var item = list[index]
    private val hand = Handler(Looper.getMainLooper())
    private var player: ExoPlayer? = null
    private var reservoir: Reservoir? = null
    private var light = false         // playing the lighter version?
    private var tries = 0
    private var failed = false
    private var over = false
    private var shape = 0f
    private var began = 0L
    private var resume = 0L // where this start() began, until it's been handled

    private val surface = SurfaceView(main)
    private val curtain = View(main).apply { setBackgroundColor(Color.BLACK) } // until there's a picture, in the right shape
    private val stage = FrameLayout(main)
    private val words = main.text("", 25).apply { gravity = Gravity.CENTER; setShadowLayer(5 * density, 0f, 1.5f * density, Color.BLACK) }
    private val wheel = ProgressBar(main).apply { indeterminateTintList = android.content.res.ColorStateList.valueOf(Color.WHITE) }
    private val message = main.text("", 18).apply { gravity = Gravity.CENTER; maxWidth = 520.dp; setShadowLayer(6f, 0f, 1f, Color.BLACK) }
    private val busy = main.column(wheel.sized(54.dp, 54.dp), message, gap = 14).apply { gravity = Gravity.CENTER_HORIZONTAL }
    private val title = main.text(item.title, 20, font = Fonts.semi, lines = 1)
    private val tip = main.text("", 16).apply { background = box(0xF01B1924.toInt(), 12); pad(16, 10); visibility = View.GONE }
    private val bar = SeekBar(main)
    private val time = main.text("", 16)
    private val play = Round(main, Icons.pause, "Pause", true) { toggle() }
    private val cc = Round(main, Icons.captions, "Captions") { openMenu() }
    private val music = !item.video
    private val controls = FrameLayout(main).apply {
        clipChildren = false
        background = GradientDrawable(GradientDrawable.Orientation.BOTTOM_TOP, intArrayOf(0xE0000000.toInt(), 0x70000000, 0, 0x20000000, 0xA0000000.toInt()))
        addView(title, FrameLayout.LayoutParams(FILL, WRAP, Gravity.TOP).apply { setMargins(48.dp, 30.dp, 48.dp, 0) })
        val buttons = if (music) main.row(Round(main, Icons.previous, "Previous song") { skip(-1) }, play, Round(main, Icons.next, "Next song") { skip(1) }, time.sized(0, WRAP, 1f), gap = 10)
        else main.row(Round(main, Icons.back10, "Back 10 seconds") { jump(-10) }, play, Round(main, Icons.ahead10, "Ahead 10 seconds") { jump(10) }, time.sized(0, WRAP, 1f), cc, gap = 10)
        addView(main.column(tip, bar.sized(FILL, 44.dp), buttons.sized(FILL), gap = 4), FrameLayout.LayoutParams(FILL, WRAP, Gravity.BOTTOM).apply { setMargins(48.dp, 0, 48.dp, 24.dp) })
    }
    private val panel = Panel(main)
    private val captions = Captions(main, item, panel, { said(it) }, { cc.icon.tint(if (it) ACCENT else TEXT) }, ::styleWords)

    override val view: View = stage.apply {
        setBackgroundColor(Color.BLACK)
        if (music) {
            addView(ImageView(main).apply { setImageResource(R.drawable.icon); rounded(28) }, FrameLayout.LayoutParams(200.dp, 200.dp, Gravity.CENTER).apply { bottomMargin = 60.dp })
        } else addView(surface, FrameLayout.LayoutParams(FILL, FILL, Gravity.CENTER))
        addView(curtain, FrameLayout.LayoutParams(FILL, FILL))
        addView(controls, FrameLayout.LayoutParams(FILL, FILL))
        addView(words, FrameLayout.LayoutParams(FILL, WRAP, Gravity.BOTTOM).apply { setMargins(64.dp, 0, 64.dp, 30.dp) })
        addView(busy, FrameLayout.LayoutParams(WRAP, WRAP, Gravity.CENTER))
        addView(panel, FrameLayout.LayoutParams(380.dp, WRAP, Gravity.BOTTOM or Gravity.END).apply { setMargins(0, 40.dp, 48.dp, 124.dp) })
    }

    override fun opened() {
        main.window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        light = item.small > 0 && Phone.playsLighter
        start(from)
        if (!music) captions.open()
        play.requestFocus()
        wake()
        hand.post(often)
        hand.postDelayed(rarely, 10000)
    }

    override fun closed() {
        over = true
        remember()
        hand.removeCallbacksAndMessages(null)
        captions.close()
        stop()
        Diary.clear()
        main.window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
    }

    // ---- Playing

    private fun start(at: Double) {
        stop()
        failed = false
        began = SystemClock.elapsedRealtime()
        resume = (at * 1000).toLong()
        Diary.note("Opening ${item.ext}, ${size(if (light) item.small else item.size)}${if (light) ", lighter" else ""}, from ${at.toInt()} s")
        loading(true)
        val path = "/media/${item.id}" + if (light) "?v=small" else ""
        val water = try { Reservoir(path, if (light) item.small else item.size, main.cacheDir) } catch (_: Exception) { return stopped("This TV is out of storage space. Remove an app you don't use, then try again.") }
        reservoir = water
        // What's ahead is mostly kept on the TV's storage, so only a little has to be in its small memory.
        val memory = (Runtime.getRuntime().maxMemory() / 4).coerceIn(12L shl 20, 32L shl 20).toInt()
        val load = DefaultLoadControl.Builder().setBufferDurationsMs(20000, 50000, 1000, 12000).setTargetBufferBytes(memory).setPrioritizeTimeOverSizeThresholds(false).build()
        val p = ExoPlayer.Builder(main, DefaultRenderersFactory(main).setEnableDecoderFallback(true)).setLoadControl(load).build()
        player = p
        p.setAudioAttributes(AudioAttributes.Builder().setUsage(C.USAGE_MEDIA).setContentType(if (music) C.AUDIO_CONTENT_TYPE_MUSIC else C.AUDIO_CONTENT_TYPE_MOVIE).build(), true)
        p.trackSelectionParameters = p.trackSelectionParameters.buildUpon().setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true).build() // Captions does these
        if (!music) p.setVideoSurfaceView(surface)
        p.addListener(Ears())
        p.setMediaSource(ProgressiveMediaSource.Factory({ Tap(water) }, extractors()).createMediaSource(MediaItem.fromUri("sanctuary://phone$path")), (at * 1000).toLong())
        p.playWhenReady = true
        p.prepare()
    }

    private fun stop() {
        player?.release()
        player = null
        reservoir?.stop()
        reservoir = null
    }

    /** Some big MKV files have no table of contents. The iPhone can make one, so jumping still works. */
    private fun extractors() = ExtractorsFactory {
        DefaultExtractorsFactory().createExtractors().map { if (it is MatroskaExtractor) WithContents(it, item.id) else it }.toTypedArray()
    }

    private inner class Ears : Player.Listener {
        override fun onPlaybackStateChanged(state: Int) {
            loading(state == Player.STATE_BUFFERING)
            if (state == Player.STATE_READY) { length(); progress() }
            if (state == Player.STATE_ENDED) { remember(); if (music && index < list.lastIndex) skip(1) else if (!over) hand.post { main.close(this@PlayerScreen) } }
        }
        override fun onPlayWhenReadyChanged(on: Boolean, why: Int) {
            play.icon.show(if (on) Icons.pause else Icons.play)
            play.contentDescription = if (on) "Pause" else "Play"
            if (!on) remember()
            wake()
        }
        override fun onVideoSizeChanged(s: VideoSize) {
            if (s.width > 0 && s.height > 0) fit(s.width * s.pixelWidthHeightRatio / s.height)
        }
        override fun onRenderedFirstFrame() {
            Diary.note("Picture after ${SystemClock.elapsedRealtime() - began} ms")
            curtain.visibility = View.GONE
        }
        override fun onTracksChanged(t: Tracks) {
            if (t.isEmpty) return
            for (g in t.groups) for (i in 0 until g.length) if (g.isTrackSelected(i)) g.getTrackFormat(i).let { f ->
                Diary.note("${f.sampleMimeType} ${f.codecs ?: ""} " + if (f.width > 0) "${f.width}x${f.height} ${f.frameRate} fps" else "${f.channelCount} channels")
                if (f.width > 0 && f.height > 0) { // known before the first picture, so the screen is ready for it
                    val sideways = f.rotationDegrees == 90 || f.rotationDegrees == 270
                    fit(if (sideways) f.height / (f.width * f.pixelWidthHeightRatio) else f.width * f.pixelWidthHeightRatio / f.height)
                }
            }
            // Start on the nearest full picture before the place. Exactly there, it would have to go through everything in between.
            if (resume > 0) { val to = resume; resume = 0; player?.run { setSeekParameters(SeekParameters.PREVIOUS_SYNC); seekTo(to) } }
            val silent = t.containsType(C.TRACK_TYPE_AUDIO) && !t.isTypeSupported(C.TRACK_TYPE_AUDIO)
            if (!music && !t.isTypeSupported(C.TRACK_TYPE_VIDEO)) return fallBack("This TV can't play this video.")
            if (silent) { if (music) stopped("This TV can't play that song.") else said("This TV can't play this video's sound.") }
        }
        override fun onPlayerError(e: PlaybackException) {
            Diary.note("Player: ${e.errorCodeName}, ${generateSequence<Throwable>(e) { it.cause }.last()}")
            val known = generateSequence<Throwable>(e) { it.cause }.filterIsInstance<Trouble>().firstOrNull()
            if (known != null) return if (known.status == 401) hand.run { post { main.signedOut() }; Unit } else stopped(known.message!!)
            val at = (player?.currentPosition ?: 0) / 1000.0
            if (at > 1 && tries++ < 3) return start(at + tries - 1) // one bad spot. Go on just after it.
            fallBack(if (music) "This TV can't play that song." else "This video wouldn't play on this TV.")
        }
    }

    /** Makes the picture as big as fits. */
    private fun fit(s: Float) {
        if (s <= 0 || s == shape) return
        shape = s
        val wide = stage.width.takeIf { it > 0 } ?: main.resources.displayMetrics.widthPixels
        val high = stage.height.takeIf { it > 0 } ?: main.resources.displayMetrics.heightPixels
        surface.layoutParams = if (wide / high.toFloat() > s) FrameLayout.LayoutParams(Math.round(high * s), high, Gravity.CENTER) else FrameLayout.LayoutParams(wide, Math.round(wide / s), Gravity.CENTER)
    }

    private fun fallBack(why: String) {
        if (!light) return stopped(why)
        light = false // the original is still there, so try that
        hand.post { if (!over) start((player?.currentPosition ?: 0) / 1000.0) }
    }

    private fun stopped(why: String) { failed = true; busy.visibility = View.VISIBLE; wheel.visibility = View.GONE; message.text = why; wake() }

    private fun loading(on: Boolean) {
        if (failed) return
        busy.visibility = if (on) View.VISIBLE else View.GONE
        wheel.visibility = View.VISIBLE
        if (!on) { message.text = ""; quiet = 0 }
    }

    private fun toggle() { player?.let { it.playWhenReady = !it.playWhenReady } }

    private fun jump(seconds: Int) { player?.let { go(it.currentPosition + seconds * 1000L) } }
    private fun go(to: Long) {
        val p = player ?: return
        val end = p.duration
        if (!p.isCurrentMediaItemSeekable) return said("Still opening it. Try again in a moment.")
        val target = to.coerceIn(0, if (end > 0) end - 1000 else Long.MAX_VALUE)
        val far = abs(target - p.currentPosition) > 15000
        if (far) reservoir?.jump()
        p.setSeekParameters(if (far) SeekParameters.PREVIOUS_SYNC else SeekParameters.EXACT)
        p.seekTo(target)
        progress()
        wake()
    }

    private fun skip(by: Int) {
        if (by < 0 && (player?.currentPosition ?: 0) > 4000) return go(0)
        index = (index + by).takeIf { it in list.indices } ?: return
        item = list[index]
        title.text = item.title
        tries = 0
        start(0.0)
    }

    // ---- Every so often

    private var quiet = 0
    private val often = object : Runnable {
        private var beat = 0
        override fun run() {
            hand.postDelayed(this, 100)
            val p = player ?: return
            val now = captions.at(p.currentPosition / 1000.0)
            if (now != words.text) words.text = now
            if (beat++ % 5 == 0) progress()
            if (beat % 10 == 0 && !failed) { // loading is just the wheel, unless nothing arrives at all for a while
                quiet = if (p.playbackState == Player.STATE_BUFFERING && reservoir?.arriving() == false) quiet + 1 else 0
                message.text = if (quiet > 12) "Nothing is coming in from your iPhone. Check that it's online and Sanctuary is on." else ""
            }
        }
    }
    private val rarely = object : Runnable {
        override fun run() { hand.postDelayed(this, 10000); if (player?.isPlaying == true) remember() }
    }

    private fun length() { bar.length = player?.duration?.takeIf { it > 0 } ?: 0 }

    private fun progress() {
        val p = player ?: return
        if (bar.length <= 0) length()
        if (bar.length <= 0) { time.text = ""; return }
        val bytes = (if (light) item.small else item.size).coerceAtLeast(1)
        bar.show(p.currentPosition, p.bufferedPosition + (reservoir?.ready() ?: 0) * bar.length / bytes)
        time.text = "${clock(bar.shown)} / ${clock(bar.length)}"
    }

    private fun remember() {
        val p = player ?: return
        val id = item.id
        val at = p.currentPosition / 1000.0
        val duration = p.duration / 1000.0
        if (music || p.duration <= 0 || at <= 0) return
        main.scope.launch { try { Phone.ask("/api/position/$id", json = JSONObject().put("at", at).put("duration", duration)) } catch (_: Trouble) {} }
    }

    // ---- Controls

    private val shown get() = controls.alpha > 0.5f
    private val hide = Runnable { if (player?.playWhenReady == true && !failed && !music && !panel.open && !bar.moving) controls.animate().alpha(0f).setDuration(200).withEndAction { lift() } }
    private fun wake() {
        if (over) return
        controls.animate().cancel()
        controls.alpha = 1f
        lift()
        hand.removeCallbacks(hide)
        hand.postDelayed(hide, 3500)
    }
    private fun lift() { words.translationY = if (shown) -128f * density else 0f }
    private val hush = Runnable { tip.visibility = View.GONE }
    private fun said(text: String) {
        if (over) return
        tip.text = text
        tip.visibility = View.VISIBLE
        hand.removeCallbacks(hush)
        hand.postDelayed(hush, 9000)
        wake()
    }

    private fun styleWords(size: Float, dark: Boolean) {
        words.setTextSize(android.util.TypedValue.COMPLEX_UNIT_DIP, 25 * size)
        captions.dark = dark
    }

    private fun openMenu() { panel.open = true; captions.menu(); wake() }
    private fun closeMenu() { panel.open = false; cc.requestFocus(); wake() }

    override fun back(): Boolean = when {
        panel.open -> { if (!panel.back()) closeMenu(); true }
        bar.moving -> { bar.cancel(); true }
        shown && !music && !failed && player?.playWhenReady == true -> { hand.removeCallbacks(hide); hide.run(); true }
        else -> false
    }

    override fun returned() { super.returned(); wake() }

    override fun key(event: KeyEvent): Boolean {
        val down = event.action == KeyEvent.ACTION_DOWN
        val first = down && event.repeatCount == 0
        when (event.keyCode) {
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE, KeyEvent.KEYCODE_HEADSETHOOK -> { if (first) toggle(); return true }
            KeyEvent.KEYCODE_MEDIA_PLAY -> { if (first) player?.play(); return true }
            KeyEvent.KEYCODE_MEDIA_PAUSE, KeyEvent.KEYCODE_MEDIA_STOP -> { if (first) player?.pause(); return true }
            KeyEvent.KEYCODE_MEDIA_REWIND -> { if (down) { wake(); bar.nudge(-1, event.repeatCount) }; return true }
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> { if (down) { wake(); bar.nudge(1, event.repeatCount) }; return true }
            KeyEvent.KEYCODE_MEDIA_NEXT -> { if (first && music) skip(1); return true }
            KeyEvent.KEYCODE_MEDIA_PREVIOUS -> { if (first && music) skip(-1); return true }
            KeyEvent.KEYCODE_MENU -> { if (first && !music) { if (panel.open) closeMenu() else openMenu() }; return true }
        }
        if (panel.open) { if (down) wake(); return false }
        val arrow = when (event.keyCode) { KeyEvent.KEYCODE_DPAD_LEFT -> -1; KeyEvent.KEYCODE_DPAD_RIGHT -> 1; else -> 0 }
        val ours = arrow != 0 || event.keyCode in listOf(KeyEvent.KEYCODE_DPAD_UP, KeyEvent.KEYCODE_DPAD_DOWN, KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER)
        if (!ours) return false
        if (down && !shown) { // the press that brings the controls up isn't meant for what's selected on them
            swallow = event.keyCode
            if (arrow != 0) { bar.requestFocus(); wake(); bar.nudge(arrow, 0) } else { play.requestFocus(); wake() }
            return true
        }
        if (swallow == event.keyCode) {
            if (down && arrow != 0) { swallow = 0 } else { if (!down) swallow = 0; return true }
        }
        if (down) wake()
        return false
    }
    private var swallow = 0

    /** The bar with the position. Left and right move it, faster when held, and the video follows a moment later. */
    private inner class SeekBar(c: Context) : View(c) {
        var length = 0L
        var moving = false; private set
        private var at = 0L
        private var here = 0L
        private var target = 0L
        private val pen = Paint(Paint.ANTI_ALIAS_FLAG)
        private val glow = Glow()
        private val settle = Runnable { moving = false; at = target; go(target) }
        val shown get() = if (moving) target else at
        init { isFocusable = true; contentDescription = "Position" }

        fun show(now: Long, ready: Long) { at = now; here = ready; invalidate() }
        fun cancel() { hand.removeCallbacks(settle); moving = false; invalidate() }
        fun nudge(way: Int, held: Int) {
            if (length <= 0) return
            if (!moving) { target = at; moving = true }
            val step = when { held < 4 -> 10; held < 16 -> 20; held < 40 -> 45; else -> 90 }
            target = (target + way * step * 1000L).coerceIn(0, maxOf(0, length - 1000))
            hand.removeCallbacks(settle)
            hand.postDelayed(settle, 600)
            progress()
            invalidate()
        }
        override fun onKeyDown(code: Int, event: KeyEvent): Boolean = when (code) {
            KeyEvent.KEYCODE_DPAD_LEFT -> { nudge(-1, event.repeatCount); true }
            KeyEvent.KEYCODE_DPAD_RIGHT -> { nudge(1, event.repeatCount); true }
            KeyEvent.KEYCODE_DPAD_CENTER, KeyEvent.KEYCODE_ENTER -> {
                if (event.repeatCount == 0) if (moving) { hand.removeCallbacks(settle); settle.run() } else toggle()
                true
            }
            else -> super.onKeyDown(code, event)
        }
        override fun onFocusChanged(on: Boolean, way: Int, from: android.graphics.Rect?) { super.onFocusChanged(on, way, from); invalidate() }
        override fun onDraw(canvas: Canvas) {
            val y = height * .68f
            val half = (if (isFocused) 4 else 3) * density
            val side = 8 * density
            val wide = width - 2 * side
            fun part(share: Float, colour: Int) { pen.color = colour; canvas.drawRoundRect(side, y - half, side + wide * share.coerceIn(0f, 1f), y + half, half, half, pen) }
            part(1f, 0x40FFFFFF)
            if (length <= 0) return
            part(here / length.toFloat(), 0x60FFFFFF)
            val share = shown / length.toFloat()
            part(share, ACCENT)
            val x = side + wide * share
            pen.color = Color.WHITE
            val dot = (if (isFocused) 9 else 7) * density
            canvas.drawCircle(x, y, dot, pen)
            if (isFocused) glow.draw(canvas, x - dot, y - dot, x + dot, y + dot, dot)
            if (moving) {
                pen.textSize = 18 * density
                pen.typeface = Fonts.semi
                pen.textAlign = Paint.Align.CENTER
                canvas.drawText(clock(target), x.coerceIn(side + 30 * density, width - side - 30 * density), y - 17 * density, pen)
            }
        }
    }
}

/** Lets the player read from the reservoir. */
@OptIn(UnstableApi::class)
private class Tap(private val water: Reservoir) : BaseDataSource(true) {
    private var spec: Spec? = null
    private var at = 0L
    private var left = 0L
    override fun open(s: Spec): Long {
        transferInitializing(s)
        if (s.position > water.size) throw DataSourceException(PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE)
        spec = s
        at = s.position
        left = if (s.length == C.LENGTH_UNSET.toLong()) water.size - at else minOf(s.length, water.size - at)
        transferStarted(s)
        return left
    }
    override fun read(into: ByteArray, offset: Int, length: Int): Int {
        if (length == 0) return 0
        if (left <= 0) return C.RESULT_END_OF_INPUT
        val some = water.read(at, into, offset, minOf(length.toLong(), left).toInt())
        if (some < 0) return C.RESULT_END_OF_INPUT
        at += some
        left -= some
        bytesTransferred(some)
        return some
    }
    override fun getUri() = spec?.uri
    override fun close() { if (spec != null) { spec = null; transferEnded() } }
}

@OptIn(UnstableApi::class)
private class WithContents(private val inner: Extractor, private val id: String) : Extractor {
    override fun sniff(input: ExtractorInput) = inner.sniff(input)
    override fun read(input: ExtractorInput, seek: PositionHolder) = inner.read(input, seek)
    override fun seek(position: Long, timeUs: Long) = inner.seek(position, timeUs)
    override fun release() = inner.release()
    override fun getUnderlyingImplementation(): Extractor = inner
    override fun init(output: ExtractorOutput) = inner.init(object : ExtractorOutput by output {
        override fun seekMap(map: SeekMap) = output.seekMap(if (map.isSeekable) map else made(map.durationUs) ?: map)
    })

    private fun made(length: Long): SeekMap? = runCatching {
        val all = JSONObject(Phone.fetch("/api/contents/$id", patience = 120000).toString(Charsets.UTF_8)).optJSONArray("") ?: return null
        val points = List(all.length() / 2) { SeekPoint(all.getLong(2 * it) * 1000, all.getLong(2 * it + 1)) }
        if (points.size < 2) return null
        object : SeekMap {
            override fun isSeekable() = true
            override fun getDurationUs() = if (length > 0) length else points.last().timeUs
            override fun getSeekPoints(timeUs: Long): SeekMap.SeekPoints {
                val i = points.indexOfLast { it.timeUs <= timeUs }.coerceAtLeast(0)
                return if (i == points.lastIndex || points[i].timeUs == timeUs) SeekMap.SeekPoints(points[i]) else SeekMap.SeekPoints(points[i], points[i + 1])
            }
        }
    }.getOrNull()
}
