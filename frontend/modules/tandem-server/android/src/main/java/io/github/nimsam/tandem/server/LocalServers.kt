package io.github.nimsam.tandem.server

import android.content.Context
import android.os.StatFs
import android.util.Log
import java.io.File
import java.io.FilterInputStream
import java.io.IOException
import java.io.InputStream
import java.net.HttpURLConnection
import java.net.InetSocketAddress
import java.net.Socket
import java.net.URL
import kotlin.concurrent.thread
import org.tukaani.xz.XZInputStream

/**
 * Runs the app's two servers on the phone, so it needs no outside service:
 *
 *  - MOTIS, the routing engine, on 127.0.0.1:8082, with Montreal's timetables,
 *    street network, geocoder and map tiles.
 *  - The Go backend on 127.0.0.1:8080, which the app's screens talk to.
 *
 * Both are command-line programs shipped in the APK as jniLibs
 * (libmotis.so, libtandem.so). Android only lets an app execute files from
 * its native library directory, which is why they carry a .so name.
 *
 * MOTIS reads its data from real files, so on the first launch after an
 * install or update the data is unpacked from the APK's assets into the app's
 * own storage. Later launches go straight to starting the servers.
 */
object LocalServers {
  private const val TAG = "TandemServer"
  private const val BACKEND_PORT = 8080
  private const val MOTIS_PORT = 8082
  private const val STARTUP_TIMEOUT_MS = 240_000L
  private const val MAX_RESTARTS = 3

  @Volatile private var stage = "unpacking"
  @Volatile private var progress = 0.0
  @Volatile private var message = ""
  private var started = false
  private val processes = mutableMapOf<String, Process>()
  private val restarts = mutableMapOf<String, Int>()

  fun status(): Map<String, Any> = mapOf("stage" to stage, "progress" to progress, "message" to message)

  @Synchronized
  fun start(context: Context) {
    if (started) return
    started = true
    val app = context.applicationContext
    thread(name = "tandem-servers", isDaemon = true) { run(app) }
  }

  @Synchronized
  fun restart(context: Context) {
    stopAll()
    restarts.clear()
    started = false
    stage = "starting"
    message = ""
    start(context)
  }

  private fun run(ctx: Context) {
    try {
      val routing = File(ctx.filesDir, "routing")
      unpack(ctx, routing)
      stage = "starting"
      launchMissing(ctx, routing)
      waitUntilUp()
      stage = "ready"
      Log.i(TAG, "servers ready")
      supervise(ctx, routing)
    } catch (e: Exception) {
      Log.e(TAG, "could not start the servers", e)
      message = e.message ?: e.toString()
      stage = "error"
    }
  }

  // --- unpacking ------------------------------------------------------------

  private fun unpack(ctx: Context, routing: File) {
    // VERSION: first line identifies the data, second is its unpacked size in bytes.
    val version = ctx.assets.open("routing/VERSION").bufferedReader().readLines()
    val marker = File(routing, "VERSION")
    if (marker.exists() && marker.readLines().firstOrNull() == version.first()) {
      progress = 1.0
      return
    }
    stage = "unpacking"
    Log.i(TAG, "unpacking routing data ${version.first()}")
    routing.deleteRecursively()
    routing.mkdirs()

    val needed = version.getOrNull(1)?.toLongOrNull() ?: 0L
    val free = StatFs(ctx.filesDir.path).availableBytes
    if (needed > 0 && free < needed + 100_000_000L) {
      throw IOException(
        "Not enough free space: the timetables and map need %.1f GB, the phone has %.1f GB free."
          .format(needed / 1e9, free / 1e9),
      )
    }

    val asset = "routing/data.tar.xz"
    val total = ctx.assets.openFd(asset).use { it.length }.toDouble()
    val root = routing.canonicalPath + File.separator
    val counted = Counting(ctx.assets.open(asset))
    XZInputStream(counted.buffered(1 shl 16)).buffered(1 shl 16).use { xz ->
      untar(xz) { name, isDirectory, body ->
        val out = File(routing, name)
        if (!out.canonicalPath.startsWith(root)) throw IOException("bad entry $name")
        if (isDirectory) {
          out.mkdirs()
        } else {
          out.parentFile?.mkdirs()
          out.outputStream().use { body.copyTo(it, 1 shl 16) }
        }
        progress = (counted.count / total).coerceAtMost(1.0)
      }
    }
    marker.writeText(version.joinToString("\n"))
    progress = 1.0
  }

  /**
   * Reads a ustar archive (what build_apk.sh writes: plain files and
   * directories, `tar --format=ustar`), calling [entry] for each member with
   * a stream limited to that member's bytes.
   */
  private fun untar(input: InputStream, entry: (String, Boolean, InputStream) -> Unit) {
    val header = ByteArray(512)
    while (true) {
      if (!readFully(input, header)) throw IOException("truncated archive")
      if (header.all { it.toInt() == 0 }) return // end of archive
      fun text(from: Int, len: Int) = String(header, from, len, Charsets.UTF_8).substringBefore('\u0000')
      val prefix = text(345, 155)
      val name = text(0, 100).let { if (prefix.isEmpty()) it else "$prefix/$it" }
      val size = text(124, 12).trim().ifEmpty { "0" }.toLong(8)
      val type = header[156].toInt().toChar()
      val body = Limited(input, size)
      when (type) {
        '0', '\u0000' -> entry(name, false, body)
        '5' -> entry(name, true, body)
        else -> {} // links and the like: not produced by build_apk.sh
      }
      body.skipRest()
      val padding = (512 - size % 512) % 512
      if (padding > 0 && !readFully(input, ByteArray(padding.toInt()))) throw IOException("truncated archive")
    }
  }

  private fun readFully(input: InputStream, buffer: ByteArray): Boolean {
    var off = 0
    while (off < buffer.size) {
      val n = input.read(buffer, off, buffer.size - off)
      if (n < 0) return false
      off += n
    }
    return true
  }

  /** The next [size] bytes of [input], and no more. */
  private class Limited(input: InputStream, private var left: Long) : FilterInputStream(input) {
    override fun read(): Int = if (left <= 0) -1 else super.read().also { if (it >= 0) left-- }
    override fun read(b: ByteArray, off: Int, len: Int): Int {
      if (left <= 0) return -1
      return super.read(b, off, minOf(len.toLong(), left).toInt()).also { if (it > 0) left -= it }
    }
    override fun close() {} // the archive stays open for the next member
    fun skipRest() {
      val scratch = ByteArray(1 shl 16)
      while (left > 0) if (read(scratch, 0, scratch.size) < 0) throw IOException("truncated archive")
    }
  }

  private class Counting(input: InputStream) : FilterInputStream(input) {
    @Volatile var count = 0L
    override fun read(): Int = super.read().also { if (it >= 0) count++ }
    override fun read(b: ByteArray, off: Int, len: Int): Int =
      super.read(b, off, len).also { if (it > 0) count += it }
  }

  // --- processes ------------------------------------------------------------

  @Synchronized
  private fun launchMissing(ctx: Context, routing: File) {
    val lib = ctx.applicationInfo.nativeLibraryDir
    val logs = File(ctx.filesDir, "logs").apply { mkdirs() }

    // A server left over from an earlier run of the app is reused as it is.
    if (!portOpen(MOTIS_PORT) && processes["motis"]?.isAlive != true) {
      processes["motis"] = ProcessBuilder("$lib/libmotis.so", "server", "-d", File(routing, "data").path)
        .directory(routing)
        .redirectErrorStream(true)
        .redirectOutput(File(logs, "motis.log"))
        .also { it.environment().putAll(baseEnv(ctx)) }
        .start()
    }
    if (!backendUp() && processes["backend"]?.isAlive != true) {
      processes["backend"] = ProcessBuilder("$lib/libtandem.so")
        .directory(ctx.filesDir)
        .redirectErrorStream(true)
        .redirectOutput(File(logs, "backend.log"))
        .also {
          it.environment().putAll(baseEnv(ctx))
          it.environment().putAll(
            mapOf(
              "PORT" to "$BACKEND_PORT",
              "ENV" to "production",
              "DATA_PATH" to File(ctx.filesDir, "app.db").path,
              "WEIGHTS_PATH" to File(ctx.filesDir, "weights.json").path,
              "TRANSIT_API_URL" to "http://127.0.0.1:$MOTIS_PORT",
              "ML_AGENT_URL" to "embedded",
            ),
          )
        }
        .start()
    }
  }

  private fun baseEnv(ctx: Context) = mapOf(
    "HOME" to ctx.filesDir.path,
    "TMPDIR" to ctx.cacheDir.path,
    "TZ" to "America/Toronto",
  )

  private fun waitUntilUp() {
    val deadline = System.currentTimeMillis() + STARTUP_TIMEOUT_MS
    while (System.currentTimeMillis() < deadline) {
      if (portOpen(MOTIS_PORT) && backendUp()) return
      for ((name, p) in synchronized(this) { processes.toMap() }) {
        if (!p.isAlive) throw IOException("The $name server stopped while starting (exit ${p.exitValue()}).")
      }
      Thread.sleep(300)
    }
    throw IOException("The servers did not start in time.")
  }

  /** Restarts a server that stops, a few times, so one crash does not leave the app without routes. */
  private fun supervise(ctx: Context, routing: File) {
    while (true) {
      Thread.sleep(2000)
      val dead = synchronized(this) { processes.filterValues { !it.isAlive }.keys }
      if (dead.isEmpty()) continue
      for (name in dead) {
        val n = (restarts[name] ?: 0) + 1
        restarts[name] = n
        Log.w(TAG, "$name stopped; restart $n of $MAX_RESTARTS")
        if (n > MAX_RESTARTS) throw IOException("The $name server keeps stopping.")
      }
      stage = "starting"
      launchMissing(ctx, routing)
      waitUntilUp()
      stage = "ready"
    }
  }

  @Synchronized
  private fun stopAll() {
    processes.values.forEach { it.destroy() }
    processes.clear()
  }

  private fun portOpen(port: Int): Boolean = try {
    Socket().use { it.connect(InetSocketAddress("127.0.0.1", port), 300) }
    true
  } catch (e: IOException) {
    false
  }

  private fun backendUp(): Boolean = try {
    val c = URL("http://127.0.0.1:$BACKEND_PORT/health").openConnection() as HttpURLConnection
    c.connectTimeout = 500
    c.readTimeout = 2000
    try { c.responseCode == 200 } finally { c.disconnect() }
  } catch (e: IOException) {
    false
  }
}
