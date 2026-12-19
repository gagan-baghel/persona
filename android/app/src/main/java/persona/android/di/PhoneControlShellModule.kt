package persona.android.di

import android.app.Application
import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import persona.platform.phonetools.control.shell.PrivilegedShellController
import persona.platform.phonetools.control.shell.PrivilegedShellRegistry
import javax.inject.Singleton

/**
 * Production Hilt binding for the optional privileged shell layer (built-in wireless ADB and
 * optional Shizuku bridge). The returned [PrivilegedShellController] stays completely dormant
 * until both remote screen control and the privileged shell gate are explicitly enabled.
 */
@Module
@InstallIn(SingletonComponent::class)
object PhoneControlShellModule {
    @Provides
    @Singleton
    fun privilegedShellController(application: Application): PrivilegedShellController =
        PrivilegedShellRegistry.get(application)
}
