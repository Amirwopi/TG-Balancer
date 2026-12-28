package com.tgbalancer.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import androidx.core.app.NotificationCompat

class TgProxyService : Service() {

    companion object {
        const val ACTION_START = "com.tgbalancer.app.action.PROXY_START"
        const val ACTION_STOP = "com.tgbalancer.app.action.PROXY_STOP"
        private const val NOTIF_CHANNEL_ID = "tgbalancer_proxy_channel"
        private const val NOTIF_ID = 1081
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopProxy()
            return START_NOT_STICKY
        }

        createNotifChannel()
        val notif = buildNotification()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIF_ID, notif)
        }

        Thread({
            if (CoreProcessManager.mode == CoreProcessManager.RunningMode.VPN) {
                stopService(Intent(this, TgVpnService::class.java))
            }
            if (!CoreProcessManager.start(this, vpnMode = false)) {
                stopProxy()
            }
        }, "tgbalancer-socks5-init").start()

        return START_STICKY
    }

    private fun createNotifChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val nm = getSystemService(NotificationManager::class.java)
            if (nm.getNotificationChannel(NOTIF_CHANNEL_ID) == null) {
                val ch = NotificationChannel(
                    NOTIF_CHANNEL_ID,
                    "TG-Balancer SOCKS5",
                    NotificationManager.IMPORTANCE_LOW
                ).apply {
                    description = "Local SOCKS5 Proxy Service (127.0.0.1:1080)"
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
            2,
            Intent(this, TgProxyService::class.java).apply { action = ACTION_STOP },
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        return NotificationCompat.Builder(this, NOTIF_CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_vpn_key)
            .setContentTitle("TG-Balancer · SOCKS5 (:1080)")
            .setContentText("پروکسی محلی 127.0.0.1:1080 فعال است")
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(0, "توقف", stopIntent)
            .build()
    }

    private fun stopProxy() {
        CoreProcessManager.stop()
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        CoreProcessManager.stop()
        super.onDestroy()
    }
}
