package dev.mygo

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import android.util.Log
import org.json.JSONObject

/**
 * Go 侧 ada_resident 插件的 Android 入口。方法在 UI 线程执行；前台服务只在
 * 应用仍在前台时由 Go 申请，回到前台后重复 start 会刷新同一个常驻通知。
 */
class AdaResidentPlugin : MyGoPlugin {
    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        val app = PluginHost.context
        when (method) {
            "start" -> {
                try {
                    val intent = Intent(app, AdaResidentService::class.java)
                        .putExtra(AdaResidentService.EXTRA_TITLE, args.optString("title"))
                        .putExtra(AdaResidentService.EXTRA_TEXT, args.optString("text"))
                    app.startForegroundService(intent)
                    reply.success(mapOf("active" to true))
                } catch (e: Exception) {
                    Log.w(AdaResidentService.TAG, "start resident service: ${e.message}")
                    reply.failure(PluginFailure("StartFailed", e.message ?: e.javaClass.simpleName))
                }
            }
            "stop" -> {
                app.stopService(Intent(app, AdaResidentService::class.java))
                reply.success(mapOf("active" to false))
            }
            "status" -> reply.success(mapOf("active" to AdaResidentService.active))
            else -> reply.failure(PluginFailure("UnknownMethod", method))
        }
    }
}

/**
 * 持久前台服务：specialUse 类型用于维持用户主动配置的桌面助手连接。它不播放
 * 声音（IMPORTANCE_LOW），常驻通知可点击回到应用；START_STICKY 让系统在内存
 * 回收后尝试重新拉起服务，随后由 Go 侧自动重连恢复房间。
 */
class AdaResidentService : Service() {
    companion object {
        const val TAG = "AdaResident"
        const val EXTRA_TITLE = "ada.resident.title"
        const val EXTRA_TEXT = "ada.resident.text"
        private const val CHANNEL = "ada.resident"
        private const val NOTIFICATION_ID = 0x61646171

        @Volatile
        var active: Boolean = false
            private set
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        // START_STICKY 被系统重新拉起时没有 Activity，也不会自动进入 Go main；
        // headless 启动让已保存的中继配置恢复自动连接。首次由 Go 申请时已启动，调用是幂等的。
        if (intent == null) HostImpl.startHeadless(applicationContext)
        val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (manager.getNotificationChannel(CHANNEL) == null) {
            val channel = NotificationChannel(CHANNEL, "A哒后台常驻", NotificationManager.IMPORTANCE_LOW)
            channel.description = "保持与桌面的连接，接收完成提示并自动重连"
            channel.setShowBadge(false)
            manager.createNotificationChannel(channel)
        }
        val title = intent?.getStringExtra(EXTRA_TITLE)?.takeIf { it.isNotBlank() } ?: "A哒正在后台运行"
        val text = intent?.getStringExtra(EXTRA_TEXT)?.takeIf { it.isNotBlank() } ?: "保持连接、消息提示与自动重连"
        val open = Intent(this, MyGoActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        val pending = PendingIntent.getActivity(
            this, NOTIFICATION_ID, open,
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val notification = Notification.Builder(this, CHANNEL)
            .setSmallIcon(applicationInfo.icon)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(Notification.BigTextStyle().bigText(text))
            .setContentIntent(pending)
            .setOngoing(true)
            .setAutoCancel(false)
            .setOnlyAlertOnce(true)
            .setShowWhen(false)
            .setCategory(Notification.CATEGORY_SERVICE)
            .build()
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                startForeground(NOTIFICATION_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
            } else {
                startForeground(NOTIFICATION_ID, notification)
            }
        } catch (e: Exception) {
            Log.w(TAG, "foreground service unavailable: ${e.message}")
            active = false
            stopSelf()
            return START_NOT_STICKY
        }
        active = true
        return START_STICKY
    }

    override fun onDestroy() {
        active = false
        super.onDestroy()
    }
}
