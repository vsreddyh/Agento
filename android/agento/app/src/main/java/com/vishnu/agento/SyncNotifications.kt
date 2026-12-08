package com.vishnu.agento

import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.os.Build
import android.content.pm.ServiceInfo
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.work.ForegroundInfo

/** Shared low-priority notification bits required for foreground sync (Service and Worker reuse one channel). */
object SyncNotifications {
    private const val TAG = "SyncNotifications"
    private const val CHANNEL_ID = "health_sync"
    private const val NOTIFICATION_ID = 4242

    /** Creates the sync channel once; no-op on later calls and required before posting on Android 8+. */
    fun ensureChannel(context: Context) {
        val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (nm.getNotificationChannel(CHANNEL_ID) == null) {
            val channel = NotificationChannel(
                CHANNEL_ID,
                context.getString(R.string.channel_name),
                NotificationManager.IMPORTANCE_LOW,
            ).apply {
                description = context.getString(R.string.channel_desc)
            }
            nm.createNotificationChannel(channel)
        }
    }

    /** Builds the ongoing DATA_SYNC ForegroundInfo shared by SyncService and SyncWorker. */
    fun foregroundInfo(context: Context): ForegroundInfo {
        ensureChannel(context)
        val notification = NotificationCompat.Builder(context, CHANNEL_ID)
            .setContentTitle(context.getString(R.string.sync_notif_title))
            .setContentText(context.getString(R.string.sync_notif_text))
            .setSmallIcon(android.R.drawable.stat_notify_sync)
            .setOngoing(true)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .build()
        // ServiceInfo exists since 29; minSdk is 28, where a sync runs
        // untyped. The constant is inlined at compile time, so referencing
        // it unguarded would carry a 29+ API into a 28 runtime.
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            ForegroundInfo(
                NOTIFICATION_ID,
                notification,
                ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC,
            )
        } else {
            ForegroundInfo(NOTIFICATION_ID, notification)
        }
    }

    /** Its own channel, not the sync one: the sync channel is IMPORTANCE_LOW
     * for the ongoing "Syncing…" card, and a nudge that never surfaces above
     * the shade is the failure it exists to prevent (#672). Once a day at
     * most — [SyncRunner] owns that gate. */
    private const val STALE_CHANNEL_ID = "health_watch_stale"
    private const val STALE_NOTIFICATION_ID = 4243

    /**
     * Posts the "watch has gone quiet" nudge (#672). Best-effort: a missing
     * notification permission (API 33+) or a vendor manager that refuses the
     * post must never fail the sync run — success or failure — so everything
     * here is swallowed into a log line.
     */
    fun notifyWatchStale(context: Context, hours: Long) {
        notifyWatchStale(context, staleDuration(hours))
    }

    /**
     * Same nudge with a preformatted duration (tests + previews); the [Long]
     * overload is the production path. The duration mirrors the card's
     * [staleDuration] wording — "the same fact said once, out loud" only
     * holds when both sides render the same units, so a 10-day stall reads
     * "10 days" here, never "240 hours". Suffix-less on purpose: the card
     * says "10 days old", but inside "No new steps for …" the "old" would
     * read "for 10 days old".
     */
    internal fun notifyWatchStale(context: Context, age: String) {
        try {
            val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            if (nm.getNotificationChannel(STALE_CHANNEL_ID) == null) {
                nm.createNotificationChannel(
                    NotificationChannel(
                        STALE_CHANNEL_ID,
                        context.getString(R.string.watch_stale_channel),
                        NotificationManager.IMPORTANCE_DEFAULT,
                    ).apply {
                        description = context.getString(R.string.watch_stale_channel_desc)
                    },
                )
            }
            val open = android.app.PendingIntent.getActivity(
                context,
                0,
                android.content.Intent(context, MainActivity::class.java),
                android.app.PendingIntent.FLAG_UPDATE_CURRENT or
                    android.app.PendingIntent.FLAG_IMMUTABLE,
            )
            val notification = NotificationCompat.Builder(context, STALE_CHANNEL_ID)
                .setContentTitle(context.getString(R.string.watch_stale_title))
                .setContentText(context.getString(R.string.watch_stale_text, age))
                .setSmallIcon(android.R.drawable.stat_notify_error)
                .setPriority(NotificationCompat.PRIORITY_DEFAULT)
                .setAutoCancel(true)
                .setContentIntent(open)
                .build()
            nm.notify(STALE_NOTIFICATION_ID, notification)
        } catch (e: Exception) {
            Log.w(TAG, "stale-watch notification failed", e)
        }
    }
}
