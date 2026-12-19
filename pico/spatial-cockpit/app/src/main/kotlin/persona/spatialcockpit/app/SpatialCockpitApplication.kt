package persona.spatialcockpit.app

import android.app.Application
import com.pico.spatial.ui.foundation.dsl.launch

class SpatialCockpitApplication : Application() {
    override fun onCreate() {
        super.onCreate()
        launch(::mainSpatialCockpitApp)
    }
}
