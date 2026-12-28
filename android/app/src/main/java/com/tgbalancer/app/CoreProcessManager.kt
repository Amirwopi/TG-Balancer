package com.tgbalancer.app

import android.content.Context
import android.util.Log
import java.io.BufferedReader
import java.io.File
import java.io.InputStreamReader
import java.util.concurrent.CopyOnWriteArrayList

object CoreProcessManager {
    private const val TAG = "TgBalancerCore"

    enum class RunningMode {
        STOPPED,
        VPN,
        SOCKS5
    }

    @Volatile
    var mode: RunningMode = RunningMode.STOPPED
        private set

    @Volatile
    private var process: Process? = null

    private val listeners = CopyOnWriteArrayList<(RunningMode) -> Unit>()

    fun addListener(listener: (RunningMode) -> Unit) {
        listeners.add(listener)
        listener(mode)
    }

    fun removeListener(listener: (RunningMode) -> Unit) {
        listeners.remove(listener)
    }

    private fun updateMode(newMode: RunningMode) {
        mode = newMode
        for (l in listeners) {
            try {
                l(newMode)
            } catch (_: Throwable) {
            }
        }
    }

    fun ensureConfigFiles(context: Context): Triple<File, File, File> {
        val dir = context.filesDir
        val cfgFile = File(dir, "config.json")
        val proxiesFile = File(dir, "proxies.txt")
        val webProxiesFile = File(dir, "web_proxies.txt")

        if (!cfgFile.exists()) {
            cfgFile.writeText(DEFAULT_ANDROID_CONFIG.trimIndent() + "\n")
        }
        if (!proxiesFile.exists()) {
            proxiesFile.writeText("# tgbalancer upstream MTProto proxies (:1080)\n")
        }
        if (!webProxiesFile.exists()) {
            webProxiesFile.writeText("# tgbalancer upstream Web SOCKS5/HTTP proxies (:1081)\n")
        }
        return Triple(cfgFile, proxiesFile, webProxiesFile)
    }

    fun tunSocketFile(context: Context): File = File(context.filesDir, "tun.sock")

    @Synchronized
    fun start(context: Context, vpnMode: Boolean, mtu: Int = 1500): Boolean {
        stop()

        val bin = File(context.applicationInfo.nativeLibraryDir, "libtgbalancer.so")
        if (!bin.exists()) {
            Log.e(TAG, "Native binary missing: ${bin.absolutePath}")
            return false
        }

        val (cfgFile, proxiesFile, webProxiesFile) = ensureConfigFiles(context)
        val tunSock = tunSocketFile(context)
        if (tunSock.exists()) {
            tunSock.delete()
        }

        val cmd = mutableListOf(
            bin.absolutePath,
            "-config", cfgFile.absolutePath,
            "-proxies", proxiesFile.absolutePath,
            "-web-proxies", webProxiesFile.absolutePath,
            "-listen", "127.0.0.1:1080",
            "-web-listen", "127.0.0.1:1081",
            "-webui", "127.0.0.1:9090"
        )
        if (vpnMode) {
            cmd.addAll(listOf("-tun-sock", tunSock.absolutePath, "-tun-mtu", mtu.toString()))
        }

        return try {
            val pb = ProcessBuilder(cmd)
            pb.directory(context.filesDir)
            pb.redirectErrorStream(true)
            pb.environment()["HOME"] = context.filesDir.absolutePath
            pb.environment()["TMPDIR"] = context.cacheDir.absolutePath

            val proc = pb.start()
            process = proc
            updateMode(if (vpnMode) RunningMode.VPN else RunningMode.SOCKS5)

            Thread({
                try {
                    BufferedReader(InputStreamReader(proc.inputStream)).use { reader ->
                        var line: String?
                        while (reader.readLine().also { line = it } != null) {
                            Log.i(TAG, line ?: "")
                        }
                    }
                } catch (_: Throwable) {
                } finally {
                    synchronized(CoreProcessManager) {
                        if (process === proc) {
                            process = null
                            updateMode(RunningMode.STOPPED)
                        }
                    }
                }
            }, "tgbalancer-log-pump").apply {
                isDaemon = true
                start()
            }

            true
        } catch (t: Throwable) {
            Log.e(TAG, "Failed to start libtgbalancer.so", t)
            updateMode(RunningMode.STOPPED)
            false
        }
    }

    @Synchronized
    fun stop() {
        val proc = process
        process = null
        if (proc != null) {
            try {
                proc.destroy()
            } catch (_: Throwable) {
            }
            try {
                if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.O) {
                    if (!proc.waitFor(1200, java.util.concurrent.TimeUnit.MILLISECONDS)) {
                        proc.destroyForcibly()
                    }
                } else {
                    proc.destroy()
                }
            } catch (_: Throwable) {
            }
        }
        updateMode(RunningMode.STOPPED)
    }

    private const val DEFAULT_ANDROID_CONFIG = """
    {
      "listen_addr": "127.0.0.1:1080",
      "web_listen_addr": "127.0.0.1:1081",
      "web_proxy_enabled": true,
      "webui_addr": "127.0.0.1:9090",
      "webui_enabled": true,
      "proxies_file": "proxies.txt",
      "web_proxies_file": "web_proxies.txt",
      "geoip_cache_file": "geoip_cache.json",
      "fetch_proxy": "",
      "channels": [
        "https://t.me/planB_net",
        "https://t.me/mehrosaboran",
        "https://t.me/irproxy",
        "https://t.me/ProxyDaemi",
        "https://t.me/MTProxyStar",
        "https://t.me/iran_proxi",
        "https://t.me/VIVA_Proxy",
        "https://t.me/iRoProxy",
        "https://t.me/Myporoxy",
        "https://t.me/ProxyMTProto"
      ],
      "web_sources": [
        "https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt"
      ],
      "strategy": "lowest-ping",
      "top_n": 3,
      "hysteresis_ms": 10,
      "race_delay_ms": 300,
      "target_speed_mbps": 2.0,
      "preferred_countries": [],
      "strict_country_filter": false,
      "web_preferred_countries": [],
      "web_strict_country_filter": false,
      "check_interval_sec": 20,
      "check_timeout_ms": 3500,
      "dial_timeout_ms": 4000,
      "check_concurrency": 24,
      "max_dial_attempts": 3,
      "auto_fetch_interval_min": 360,
      "probe_dc": 2,
      "allow_non_telegram_direct": false,
      "log_level": "info"
    }
    """
}
