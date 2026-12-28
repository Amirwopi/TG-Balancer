package com.tgbalancer.app

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.View
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.CheckBox
import android.widget.TextView
import android.widget.Toast
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import java.net.HttpURLConnection
import java.net.URL

class MainActivity : AppCompatActivity() {

    private lateinit var btnModeVpn: Button
    private lateinit var btnModeSocks: Button
    private lateinit var btnToggle: Button
    private lateinit var btnOpenTg: Button
    private lateinit var chkOnlyTg: CheckBox
    private lateinit var txtStatus: TextView
    private lateinit var idleOverlay: View
    private lateinit var webView: WebView

    private val handler = Handler(Looper.getMainLooper())
    private var selectedVpnMode = true
    private var dashboardLoaded = false

    private val vpnConsentLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            launchVpnService()
        } else {
            Toast.makeText(this, "مجوز VPN تایید نشد", Toast.LENGTH_SHORT).show()
        }
    }

    private val notifPermLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { /* optional notification permission */ }

    private val modeListener: (CoreProcessManager.RunningMode) -> Unit = { running ->
        runOnUiThread {
            updateUI(running)
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        btnModeVpn = findViewById(R.id.btnModeVpn)
        btnModeSocks = findViewById(R.id.btnModeSocks)
        btnToggle = findViewById(R.id.btnToggle)
        btnOpenTg = findViewById(R.id.btnOpenTg)
        chkOnlyTg = findViewById(R.id.chkOnlyTg)
        txtStatus = findViewById(R.id.txtStatus)
        idleOverlay = findViewById(R.id.idleOverlay)
        webView = findViewById(R.id.webView)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            if (ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS)
                != PackageManager.PERMISSION_GRANTED
            ) {
                notifPermLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
            }
        }

        setupWebView()
        bindControls()
        CoreProcessManager.addListener(modeListener)
    }

    override fun onDestroy() {
        CoreProcessManager.removeListener(modeListener)
        handler.removeCallbacksAndMessages(null)
        super.onDestroy()
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun setupWebView() {
        webView.setBackgroundColor(Color.parseColor("#070B11"))
        webView.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            cacheMode = WebSettings.LOAD_NO_CACHE
        }
        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                val uri = request?.url ?: return false
                if (uri.scheme == "tg") {
                    openUriExternal(uri)
                    return true
                }
                return false
            }
        }
    }

    private fun bindControls() {
        btnModeVpn.setOnClickListener {
            selectedVpnMode = true
            refreshModeButtons()
        }
        btnModeSocks.setOnClickListener {
            selectedVpnMode = false
            refreshModeButtons()
        }

        btnToggle.setOnClickListener {
            if (CoreProcessManager.mode != CoreProcessManager.RunningMode.STOPPED) {
                stopAllServices()
                return@setOnClickListener
            }
            if (selectedVpnMode) {
                val prep = VpnService.prepare(this)
                if (prep != null) {
                    vpnConsentLauncher.launch(prep)
                } else {
                    launchVpnService()
                }
            } else {
                launchSocks5Service()
            }
        }

        btnOpenTg.setOnClickListener {
            if (CoreProcessManager.mode == CoreProcessManager.RunningMode.SOCKS5) {
                openUriExternal(Uri.parse("tg://socks?server=127.0.0.1&port=1080"))
            } else {
                val launch = packageManager.getLaunchIntentForPackage("org.telegram.messenger")
                    ?: packageManager.getLaunchIntentForPackage("org.thunderdog.challegram")
                if (launch != null) {
                    startActivity(launch)
                } else {
                    openUriExternal(Uri.parse("tg://resolve"))
                }
            }
        }

        refreshModeButtons()
    }

    private fun launchVpnService() {
        val intent = Intent(this, TgVpnService::class.java).apply {
            action = TgVpnService.ACTION_START
            putExtra(TgVpnService.EXTRA_ONLY_TELEGRAM_APPS, chkOnlyTg.isChecked)
        }
        ContextCompat.startForegroundService(this, intent)
        pollDashboardReady()
    }

    private fun launchSocks5Service() {
        val intent = Intent(this, TgProxyService::class.java).apply {
            action = TgProxyService.ACTION_START
        }
        ContextCompat.startForegroundService(this, intent)
        pollDashboardReady()
    }

    private fun stopAllServices() {
        dashboardLoaded = false
        when (CoreProcessManager.mode) {
            CoreProcessManager.RunningMode.VPN -> {
                startService(Intent(this, TgVpnService::class.java).apply { action = TgVpnService.ACTION_STOP })
            }
            CoreProcessManager.RunningMode.SOCKS5 -> {
                startService(Intent(this, TgProxyService::class.java).apply { action = TgProxyService.ACTION_STOP })
            }
            CoreProcessManager.RunningMode.STOPPED -> Unit
        }
        CoreProcessManager.stop()
    }

    private fun refreshModeButtons() {
        val activeBg = Color.parseColor("#143B30")
        val activeTxt = Color.parseColor("#00E5A0")
        val idleBg = Color.parseColor("#121B29")
        val idleTxt = Color.parseColor("#8B9BB4")

        btnModeVpn.setBackgroundColor(if (selectedVpnMode) activeBg else idleBg)
        btnModeVpn.setTextColor(if (selectedVpnMode) activeTxt else idleTxt)

        btnModeSocks.setBackgroundColor(if (!selectedVpnMode) activeBg else idleBg)
        btnModeSocks.setTextColor(if (!selectedVpnMode) activeTxt else idleTxt)

        chkOnlyTg.visibility = if (selectedVpnMode) View.VISIBLE else View.GONE
    }

    private fun updateUI(running: CoreProcessManager.RunningMode) {
        when (running) {
            CoreProcessManager.RunningMode.VPN -> {
                selectedVpnMode = true
                refreshModeButtons()
                txtStatus.text = "● متصل (حالت VPN خودکار تلگرام)"
                txtStatus.setTextColor(Color.parseColor("#00E5A0"))
                btnToggle.text = "قطع اتصال"
                btnToggle.setBackgroundColor(Color.parseColor("#FB7185"))
                btnToggle.setTextColor(Color.parseColor("#19060A"))
                btnOpenTg.text = "باز کردن تلگرام"
                btnModeVpn.isEnabled = false
                btnModeSocks.isEnabled = false
                chkOnlyTg.isEnabled = false
                pollDashboardReady()
            }
            CoreProcessManager.RunningMode.SOCKS5 -> {
                selectedVpnMode = false
                refreshModeButtons()
                txtStatus.text = "● متصل (SOCKS5 · 127.0.0.1:1080)"
                txtStatus.setTextColor(Color.parseColor("#22D3EE"))
                btnToggle.text = "توقف پروکسی"
                btnToggle.setBackgroundColor(Color.parseColor("#FB7185"))
                btnToggle.setTextColor(Color.parseColor("#19060A"))
                btnOpenTg.text = "ثبت در تلگرام (:1080)"
                btnModeVpn.isEnabled = false
                btnModeSocks.isEnabled = false
                chkOnlyTg.isEnabled = false
                pollDashboardReady()
            }
            CoreProcessManager.RunningMode.STOPPED -> {
                dashboardLoaded = false
                txtStatus.text = "○ متوقف — حالت دلخواه را انتخاب و متصل شوید"
                txtStatus.setTextColor(Color.parseColor("#8B9BB4"))
                btnToggle.text = "اتصال"
                btnToggle.setBackgroundColor(Color.parseColor("#00E5A0"))
                btnToggle.setTextColor(Color.parseColor("#04130D"))
                btnOpenTg.text = "تلگرام"
                btnModeVpn.isEnabled = true
                btnModeSocks.isEnabled = true
                chkOnlyTg.isEnabled = true
                idleOverlay.visibility = View.VISIBLE
                webView.visibility = View.GONE
            }
        }
    }

    private fun pollDashboardReady(attempt: Int = 0) {
        if (dashboardLoaded || CoreProcessManager.mode == CoreProcessManager.RunningMode.STOPPED) {
            return
        }
        if (attempt > 25) return
        Thread {
            val ready = try {
                val conn = URL("http://127.0.0.1:9090/api/snapshot").openConnection() as HttpURLConnection
                conn.connectTimeout = 400
                conn.readTimeout = 400
                conn.requestMethod = "GET"
                val code = conn.responseCode
                conn.disconnect()
                code in 200..299
            } catch (_: Throwable) {
                false
            }
            handler.post {
                if (ready && !dashboardLoaded && CoreProcessManager.mode != CoreProcessManager.RunningMode.STOPPED) {
                    dashboardLoaded = true
                    idleOverlay.visibility = View.GONE
                    webView.visibility = View.VISIBLE
                    webView.loadUrl("http://127.0.0.1:9090/")
                } else if (!dashboardLoaded) {
                    handler.postDelayed({ pollDashboardReady(attempt + 1) }, 250)
                }
            }
        }.start()
    }

    private fun openUriExternal(uri: Uri) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, uri))
        } catch (_: Throwable) {
            Toast.makeText(this, "اپلیکیشن تلگرام روی گوشی پیدا نشد", Toast.LENGTH_SHORT).show()
        }
    }
}
