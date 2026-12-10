package dev.mygo

import android.app.backup.BackupAgent
import android.app.backup.BackupDataInput
import android.app.backup.BackupDataOutput
import android.app.backup.FullBackupDataOutput
import android.os.ParcelFileDescriptor
import java.io.File

/**
 * The app's backup agent (android:backupAgent, with fullBackupOnly): it
 * backs up the app's files as Android does by itself, to the user's cloud
 * storage and to a new phone, unless the app turned backups off
 * (Application.SetBackup), which leaves the file NO_BACKUP in its files.
 * Android runs it in a process of the app's own, without the app.
 */
class MyGoBackupAgent : BackupAgent() {
    override fun onFullBackup(data: FullBackupDataOutput) {
        if (File(filesDir, NO_BACKUP).exists()) return
        super.onFullBackup(data)
    }

    // Key and value backups, which fullBackupOnly leaves unused.
    override fun onBackup(oldState: ParcelFileDescriptor?, data: BackupDataOutput?, newState: ParcelFileDescriptor?) {}
    override fun onRestore(data: BackupDataInput?, appVersionCode: Int, newState: ParcelFileDescriptor?) {}

    companion object {
        /** Mirrors noBackupFile in internal/mobile. */
        const val NO_BACKUP = "mygo-no-backup"
    }
}
