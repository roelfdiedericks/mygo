package dev.mygo

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import org.json.JSONObject

/**
 * Keeps the app in the foreground to Android while the user is in other
 * apps: a foreground service of special use, which shows its notification
 * for as long as it runs. Android 15 and later otherwise block an app's
 * network a few seconds after it leaves the screen.
 */
class ForegroundPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val c = PluginHost.context
        when (method) {
            "start" -> {
                val i = Intent(c, MyGoForegroundService::class.java)
                    .putExtra("title", args.optString("title"))
                    .putExtra("text", args.optString("text"))
                    .putExtra("action", args.optString("action"))
                try {
                    c.startForegroundService(i)
                } catch (e: Exception) {
                    // Android refuses one that starts while the app is in
                    // the background.
                    reply.failure(PluginFailure("refused", e.toString()))
                    return
                }
                reply.success(null)
                // Without the permission, from Android 13, the service runs
                // and its notification shows in the task manager only: once
                // allowed, it shows again.
                if (Build.VERSION.SDK_INT >= 33) {
                    PluginHost.requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS)) { granted ->
                        if (granted) runCatching { c.startForegroundService(i) }
                    }
                }
            }
            "stop" -> {
                c.stopService(Intent(c, MyGoForegroundService::class.java))
                reply.success(null)
            }
            else -> reply.failure(PluginFailure("unknown", "foreground: no method $method"))
        }
    }
}

/** The foreground service, with its notification and its one button. */
class MyGoForegroundService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.getBooleanExtra(PRESSED, false) == true) {
            PluginHost.emit("foreground", "action")
            return START_NOT_STICKY
        }
        val nm = getSystemService(NotificationManager::class.java)
        if (nm.getNotificationChannel(CHANNEL) == null) {
            nm.createNotificationChannel(NotificationChannel(CHANNEL, applicationInfo.loadLabel(packageManager), NotificationManager.IMPORTANCE_LOW))
        }
        val b = Notification.Builder(this, CHANNEL)
            .setSmallIcon(applicationInfo.icon)
            .setContentTitle(intent?.getStringExtra("title"))
            .setContentText(intent?.getStringExtra("text"))
            .setOngoing(true)
        packageManager.getLaunchIntentForPackage(packageName)?.let {
            b.setContentIntent(PendingIntent.getActivity(this, 0, it, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
        }
        val action = intent?.getStringExtra("action").orEmpty()
        if (action.isNotEmpty()) {
            val press = Intent(this, MyGoForegroundService::class.java).putExtra(PRESSED, true)
            val pi = PendingIntent.getService(this, 1, press, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            b.addAction(Notification.Action.Builder(null, action, pi).build())
        }
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(ID, b.build(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(ID, b.build())
        }
        return START_NOT_STICKY
    }

    companion object {
        const val ID = 0x6d79
        const val CHANNEL = "mygo.foreground"
        const val PRESSED = "mygo.foreground.pressed"
    }
}
