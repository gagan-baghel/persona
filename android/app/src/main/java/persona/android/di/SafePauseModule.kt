package persona.android.di

import dagger.Module
import dagger.Provides
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import persona.android.privacy.SafePauseControllerImpl
import persona.platform.phonetools.control.SafePauseController
import javax.inject.Singleton

/** Production Hilt binding for [SafePauseController], consumed by the Safe Pause home-screen widget and receivers. */
@Module
@InstallIn(SingletonComponent::class)
object SafePauseModule {
    @Provides
    @Singleton
    fun safePause(service: SafePauseControllerImpl): SafePauseController = service
}
