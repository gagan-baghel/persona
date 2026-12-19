package persona.spacepro.platform

import android.app.Application
import com.pico.spatial.ui.foundation.dsl.launch
import persona.spacepro.personaSpatialApp
import persona.spacepro.state.SpatialAppController

class PersonaSpatialApplication : Application() {
    override fun onCreate() {
        super.onCreate()
        SpatialAppController.shared.bootstrap(applicationContext)
        launch(::personaSpatialApp)
    }
}
