package sanctuary.tv

import android.graphics.Bitmap
import android.graphics.Color
import android.view.Gravity
import android.view.View
import android.view.inputmethod.EditorInfo
import android.widget.FrameLayout
import android.widget.ImageView
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.net.Inet4Address
import java.net.NetworkInterface
import java.net.ServerSocket
import java.net.Socket
import java.security.SecureRandom
import kotlin.concurrent.thread

/**
 * The first screen, seen once. The address works from anywhere, as on the website. Scanning the code is only a shortcut
 * that saves typing when the iPhone is on the same Wi-Fi.
 */
class ConnectScreen(main: Main) : Screen(main) {
    private val address = main.field("Address", action = EditorInfo.IME_ACTION_NEXT)
    private val password = main.field("Password", secret = true, action = EditorInfo.IME_ACTION_DONE) { connect() }
    private val message = main.text("", 16, BAD)
    private val go = Pill(main, "Connect", primary = true) { connect() }
    private val pairing = Pairing { at, word -> Phone.connect(at, word); main.runOnUiThread { main.start() } }

    override val view: View = FrameLayout(main).apply {
        setBackgroundColor(Color.BLACK)
        clipChildren = false
        address.setText(Phone.address.removePrefix("https://"))
        val typing = main.column(main.text("Type both from the Sanctuary app on your iPhone. You only do this once.", 17, QUIET), address.sized(FILL), password.sized(FILL), go, message, gap = 14)
        val link = pairing.address
        val scan = if (link == null) View(main)
        else main.column(
            ImageView(main).apply { setImageBitmap(code(link)); rounded(18) }.sized(170.dp, 170.dp),
            main.text("Or scan to paste them instead", 18, font = Fonts.semi),
            main.text("Only this shortcut needs your iPhone on the same Wi-Fi. Watching works from anywhere.", 15, QUIET), gap = 14)
        val title = main.row(ImageView(main).apply { setImageResource(R.drawable.icon); rounded(12) }.sized(52.dp, 52.dp), main.heading("Connect to your iPhone", 36), gap = 16)
        addView(main.column(title, main.row(typing.sized(360.dp), scan.sized(270.dp), gap = 80).apply { gravity = Gravity.TOP }, gap = 30), FrameLayout.LayoutParams(WRAP, WRAP, Gravity.CENTER))
    }

    override fun opened() { pairing.start(); address.requestFocus() }
    override fun closed() = pairing.stop()

    private fun connect() {
        message.setTextColor(QUIET)
        message.text = "Connecting..."
        main.scope.launch {
            try {
                withContext(Dispatchers.IO) { Phone.connect(address.text.toString(), password.text.toString()) }
                main.start()
            } catch (e: Trouble) { message.setTextColor(BAD); message.text = e.message }
        }
    }

    private fun code(words: String): Bitmap {
        val dots = QRCodeWriter().encode(words, BarcodeFormat.QR_CODE, 420, 420, mapOf(EncodeHintType.MARGIN to 2))
        return Bitmap.createBitmap(IntArray(420 * 420) { if (dots[it % 420, it / 420]) Color.BLACK else Color.WHITE }, 420, 420, Bitmap.Config.ARGB_8888)
    }
}

/**
 * A tiny web page on the home network, only while the first screen shows. Its address holds a random word, so only
 * somebody who can see the TV finds it.
 */
class Pairing(private val connect: (String, String) -> Unit) {
    private val letters = "abcdefghjkmnpqrstuvwxyz23456789"
    private val word = SecureRandom().let { r -> String(CharArray(8) { letters[r.nextInt(letters.length)] }) }
    private val server = runCatching { ServerSocket(8899) }.getOrElse { runCatching { ServerSocket(0) }.getOrNull() }
    val address: String? = server?.let { s -> here()?.let { "http://$it:${s.localPort}/$word" } }

    private fun here(): String? = runCatching {
        NetworkInterface.getNetworkInterfaces().toList().filter { it.isUp && !it.isLoopback }.sortedBy { if (it.name.startsWith("wlan") || it.name.startsWith("eth")) 0 else 1 }
            .flatMap { it.inetAddresses.toList() }.firstOrNull { it is Inet4Address && it.isSiteLocalAddress }?.hostAddress
    }.getOrNull()

    fun start() {
        val server = server ?: return
        thread(isDaemon = true) {
            while (!server.isClosed) {
                val visitor = try { server.accept() } catch (_: Exception) { break }
                thread(isDaemon = true) { runCatching { visitor.use(::answer) } }
            }
        }
    }
    fun stop() { runCatching { server?.close() } }

    private fun answer(s: Socket) {
        s.soTimeout = 10000
        val input = s.getInputStream().buffered()
        fun line(): String { val b = StringBuilder(); while (b.length < 4000) { val c = input.read(); if (c < 0 || c == '\n'.code) break; b.append(c.toChar()) }; return b.toString().trimEnd('\r') }
        val first = line().split(' ')
        var length = 0
        for (i in 0 until 100) { val h = line(); if (h.isEmpty()) break; if (h.startsWith("content-length:", true)) length = h.substringAfter(':').trim().toIntOrNull() ?: 0 }
        if (first.getOrNull(1) != "/$word") return send(s, "404 Not Found", "<h1>Nothing here</h1><p>Scan the code on the TV again.</p>")
        if (first[0] != "POST") return send(s, "200 OK", form("", ""))
        if (length !in 1..4096) return send(s, "400 Bad Request", form("", "That didn't work. Try again."))
        val body = ByteArray(length).also { var at = 0; while (at < length) { val n = input.read(it, at, length - at); if (n < 0) return; at += n } }.toString(Charsets.UTF_8)
        val fields = body.split('&').associate { it.substringBefore('=') to java.net.URLDecoder.decode(it.substringAfter('=', ""), "UTF-8") }
        val typed = fields["address"].orEmpty()
        try { connect(typed, fields["password"].orEmpty()) } catch (e: Trouble) { return send(s, "200 OK", form(typed, e.message ?: "That didn't work.")) }
        send(s, "200 OK", "<h1>Connected</h1><p>Your library is on the TV now. You can close this page.</p>")
    }

    private fun safe(text: String) = text.replace("&", "&amp;").replace("<", "&lt;").replace("\"", "&quot;")

    private fun form(address: String, problem: String) = """<h1>Connect your TV</h1>
<p>Copy both from the Sanctuary app on this iPhone. Sanctuary has to be on.</p>
<form method="post"><label>Address<input name="address" value="${safe(address)}" placeholder="sanctuary.example.ts.net" autocapitalize="none" autocorrect="off" spellcheck="false" inputmode="url" required></label>
<label>Password<input name="password" autocapitalize="none" autocorrect="off" spellcheck="false" autocomplete="off" required></label>
<p class="bad" role="alert">${safe(problem)}</p><button>Connect</button></form>"""

    private fun send(s: Socket, status: String, body: String) {
        val page = """<!DOCTYPE html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="dark"><title>Sanctuary</title>
<style>*{box-sizing:border-box}body{margin:0 auto;max-width:420px;padding:48px 24px;background:#000;color:#f4f2fa;font:500 17px/1.45 ui-rounded,system-ui,sans-serif}h1{font-size:34px;line-height:1.1;margin:0 0 12px}p{color:#aaa5b8;margin:0 0 20px}.bad{color:#ff8a80}label{display:block;margin-bottom:16px;color:#aaa5b8}input{display:block;width:100%;margin-top:6px;padding:14px 16px;font:inherit;color:#f4f2fa;background:#131218;border:1px solid #f0cc8566;border-radius:12px}button{width:100%;padding:15px;font:700 18px ui-rounded,system-ui,sans-serif;border:0;border-radius:99px;background:#a98ff7;color:#150c33}</style>
<body>$body</body></html>""".toByteArray()
        s.getOutputStream().run {
            write("HTTP/1.1 $status\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: ${page.size}\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n".toByteArray())
            write(page); flush()
        }
    }
}
