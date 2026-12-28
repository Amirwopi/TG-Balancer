package com.tgbalancer.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
import android.util.Log
import androidx.core.app.NotificationCompat
import java.io.File

class TgVpnService : VpnService() {

    companion object {
        private const val TAG = "TgVpnService"
        const val ACTION_START = "com.tgbalancer.app.action.VPN_START"
        const val ACTION_STOP = "com.tgbalancer.app.action.VPN_STOP"
        const val EXTRA_ONLY_TELEGRAM_APPS = "only_telegram_apps"

        private const val NOTIF_CHANNEL_ID = "tgbalancer_vpn_channel"
        private const val NOTIF_ID = 1080
        private const val TUN_MTU = 1500

        // Official Telegram DC IPv4 & IPv6 blocks routed through the split-tunnel VPN.
        // Non-Telegram traffic (banking, web, local Iranian apps) bypasses the VPN directly.
        private val TELEGRAM_ROUTES_V4 = listOf(
            "149.154.160.0" to 20,
            "91.108.4.0" to 22,
            "91.108.8.0" to 22,
            "91.108.12.0" to 22,
            "91.108.16.0" to 22,
            "91.108.20.0" to 22,
            "91.108.56.0" to 22,
            "91.105.192.0" to 23,
            "95.161.76.0" to 22,
            "185.76.151.0" to 24
        )

        private val TELEGRAM_ROUTES_V6 = listOf(
            "2001:b28:f23d::" to 48,
            "2001:b28:f23f::" to 48,
            "2001:67c:4e8::" to 48,
            "2001:b28:f23c::" to 48,
            "2a0a:f280::" to 32
        )

        private val TELEGRAM_PACKAGES = listOf(
            "org.telegram.messenger",
            "org.telegram.messenger.web",
            "org.thunderdog.challegram",
            "tw.nekomimi.nekogram",
            "xyz.nextalone.nagram",
            "org.forkgram.messenger",
            "org.telegram.plus",
            "app.nicegram",
            "com.radolyn.ayugram",
            "ir.ilmili.telegraph"
        )
    }

    @Volatile
    private var tunInterface: ParcelFileDescriptor? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopVpn()
            return START_NOT_STICKY
        }

        val onlyTgApps = intent?.getBooleanExtra(EXTRA_ONLY_TELEGRAM_APPS, false) ?: false
        startInForeground()

        Thread({
            startVpnInternal(onlyTgApps)
        }, "tgbalancer-vpn-init").start()

        return START_STICKY
    }

    private fun startVpnInternal(onlyTelegramApps: Boolean) {
        try {
            // Stop SOCKS5-only service if running.
            stopService(Intent(this, TgProxyService::class.java))

            val builder = Builder()
                .setSession("TG-Balancer VPN")
                .setMtu(TUN_MTU)
                .addAddress("10.233.233.1", 30)
                .addAddress("fd00:233::1", 126)

            for ((ip, prefix) in TELEGRAM_ROUTES_V4) {
                builder.addRoute(ip, prefix)
            }
            for ((ip, prefix) in TELEGRAM_ROUTES_V6) {
                try {
                    builder.addRoute(ip, prefix)
                } catch (_: Throwable) {
                }
            }

            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                builder.setMetered(false)
            }

            var scopedToTgApps = false
            if (onlyTelegramApps) {
                for (pkg in TELEGRAM_PACKAGES) {
                    if (isPackageInstalled(pkg)) {
                        try {
                            builder.addAllowedApplication(pkg)
                            scopedToTgApps = true
                        } catch (_: Throwable) {
                        }
                    }
                }
            }

            if (!scopedToTgApps) {
                // Exclude ourselves so libtgbalancer.so upstream proxy sockets never loop into TUN.
                try {
                    builder.addDisallowedApplication(packageName)
                } catch (e: PackageManager.NameNotFoundException) {
                    Log.w(TAG, "Could not disallow own package", e)
                }
            }

            val pfd = builder.establish()
            if (pfd == null) {
                Log.e(TAG, "VpnService.Builder.establish() returned null (consent missing?)")
                stopVpn()
                return
            }
            tunInterface?.close()
            tunInterface = pfd

            if (!CoreProcessManager.start(this, vpnMode = true, mtu = TUN_MTU)) {
                Log.e(TAG, "Failed to start Go core in VPN mode")
                stopVpn()
                return
            }

            val sockFile = CoreProcessManager.tunSocketFile(this)
            if (!sendTunFdOverUnixSocket(sockFile, pfd)) {
                Log.e(TAG, "Failed to hand off TUN fd to Go netstack")
                stopVpn()
                return
            }
            Log.i(TAG, "Android VPN mode established and bridged to Go netstack")
        } catch (t: Throwable) {
            Log.e(TAG, "VPN startup failed", t)
            stopVpn()
        }
    }

    private fun sendTunFdOverUnixSocket(sockFile: File, pfd: ParcelFileDescriptor): Boolean {
        val deadline = System.currentTimeMillis() + 6000L
        while (System.currentTimeMillis() < deadline) {
            if (sockFile.exists()) {
                try {
                    LocalSocket(LocalSocket.SOCKET_STREAM).use { sock ->
                        sock.connect(
                            LocalSocketAddress(
                                sockFile.absolutePath,
                                LocalSocketAddress.Namespace.FILESYSTEM
                            )
                        )
                        sock.setFileDescriptorsForSend(arrayOf(pfd.fileDescriptor))
                        sock.outputStream.write(1)
                        sock.outputStream.flush()
                        val ack = sock.inputStream.read()
                        if (ack >= 0) {
                            return true
                        }
                    }
                } catch (_: Throwable) {
                    // Socket created but not listening yet; retry briefly.
                }
            }
            try {
                Thread.sleep(100)
            } catch (_: InterruptedException) {
                return false
            }
        }
        return false
    }

    private fun isPackageInstalled(pkg: String): Boolean {
        return try {
            packageManager.getPackageInfo(pkg, 0)
            true
        } catch (_: Throwable) {
            false
        }
    }

    private fun startInForeground() {
        createNotifChannel()
        val notif = buildNotification()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIF_ID, notif)
        }
    }

    private fun createNotifChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val nm = getSystemService(NotificationManager::class.java)
            if (nm.getNotificationChannel(NOTIF_CHANNEL_ID) == null) {
                val ch = NotificationChannel(
                    NOTIF_CHANNEL_ID,
                    "TG-Balancer VPN",
                    NotificationManager.IMPORTANCE_LOW
                ).apply {
                    description = "Telegram MTProto Split-Tunnel VPN Service"
                }
                nm.createNotificationChannel(ch)
            }
        }
    }

    private fun buildNotification(): Notification {
        val openIntent = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val stopIntent = PendingIntent.getService(
            this,
            1,
            Intent(this, TgVpnService::class.java).apply { action = ACTION_STOP },
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        return NotificationCompat.Builder(this, NOTIF_CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_vpn_key)
            .setContentTitle("TG-Balancer · حالت VPN فعال")
            .setContentText("ترافیک تلگرام به‌صورت خودکار روی سریع‌ترین پروکسی هدایت می‌شود")
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(0, "قطع اتصال", stopIntent)
            .build()
    }

    private fun stopVpn() {
        CoreProcessManager.stop()
        try {
            tunInterface?.close()
        } catch (_: Throwable) {
        }
        tunInterface = null
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onRevoke() {
        stopVpn()
        super.onRevoke()
    }

    override fun onDestroy() {
        stopVpn()
        super.onDestroy()
    }
}
