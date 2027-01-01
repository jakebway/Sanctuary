package sanctuary.tv

import android.content.Intent
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL

/** Looks for a newer build of this app on GitHub and installs it, so the download only has to be typed in once. */
object Updater {
    private const val PLACE = "https://raw.githubusercontent.com/jakebway/Sanctuary/tv"

    private fun open(url: String) = (URL(url).openConnection() as HttpURLConnection).apply {
        connectTimeout = 12000; readTimeout = 20000
        if (responseCode != 200) throw IOException("answered $responseCode")
    }

    /** Is there a newer one? */
    suspend fun waiting(): Boolean = withContext(Dispatchers.IO) {
        runCatching { open("$PLACE/build.txt").inputStream.use { it.readBytes().toString(Charsets.UTF_8).trim().toInt() } > BuildConfig.VERSION_CODE }.getOrDefault(false)
    }

    suspend fun install(main: Main) {
        val file = File(main.cacheDir, "update/SanctuaryTV.apk")
        withContext(Dispatchers.IO) {
            file.parentFile!!.mkdirs()
            try { open("$PLACE/tv.apk").inputStream.use { from -> file.outputStream().use { from.copyTo(it) } } } catch (_: IOException) { throw Trouble("The update didn't download. Try again later.") }
        }
        main.startActivity(Intent(Intent.ACTION_VIEW).setDataAndType(FileProvider.getUriForFile(main, "sanctuary.tv.files", file), "application/vnd.android.package-archive")
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK))
    }
}
