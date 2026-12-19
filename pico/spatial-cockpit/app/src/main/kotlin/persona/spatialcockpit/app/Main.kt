package persona.spatialcockpit.app

import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import persona.spatialcockpit.ui.agentwindow.AgentFloatingWindow
import persona.spatialcockpit.ui.overview.OverviewCockpitScreen
import persona.spatialcockpit.ui.stage.MrCommandStageScreen
import persona.spatialcockpit.ui.volume.OrbRadarVolumeScreen
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.foundation.dsl.DefaultWindowContainer
import com.pico.spatial.ui.foundation.dsl.Form
import com.pico.spatial.ui.foundation.dsl.Immersion
import com.pico.spatial.ui.foundation.dsl.SpatialAppScope
import com.pico.spatial.ui.foundation.dsl.Stage
import com.pico.spatial.ui.foundation.dsl.WindowContainer
import com.pico.spatial.ui.foundation.dsl.WindowContainerSize
import com.pico.spatial.ui.foundation.dsl.WorldScale
import com.pico.spatial.ui.platform.resize.ContainerResizeType

/** The manifest id of the default window container (pico.spatial.windowcontainer.id). */
const val MAIN_WINDOW_ID = "Default"
const val CONTAINER_AGENT_WINDOW_ID = "agent_window"
const val CONTAINER_ORB_VOLUME_ID = "orb_radar_volume"
const val STAGE_MR_COMMAND_ID = "mr_command_stage"
const val TAG_ORB_VOLUME_MAIN = "orb_radar_main"
const val BUNDLE_KEY_AGENT_ID = "agent_id"

fun mainSpatialCockpitApp(scope: SpatialAppScope) = with(scope) {
    DefaultWindowContainer {
        PicoTheme {
            // 1280 dp: the header metrics and actions at headset text sizes do not fit 1120 dp.
            OverviewCockpitScreen(
                modifier = Modifier.windowConstraints(minWidth = 1280.dp, minHeight = 860.dp)
            )
        }
    }

    WindowContainer(
        id = CONTAINER_AGENT_WINDOW_ID,
        form = Form.Planar,
        // Taller than the prototype: the confirmation card, steps, quick replies and input at headset sizes
        // otherwise leave no room for the conversation.
        defaultSize = WindowContainerSize(width = 680.dp, height = 900.dp),
        resizeType = ContainerResizeType.ContentMinSize,
        worldScale = WorldScale.Dynamic,
        enableMaterialBackground = true
    ) {
        PicoTheme {
            AgentFloatingWindow(
                modifier = Modifier.windowConstraints(minWidth = 600.dp, minHeight = 820.dp)
            )
        }
    }

    WindowContainer(
        id = CONTAINER_ORB_VOLUME_ID,
        form = Form.Volumetric,
        defaultSize = WindowContainerSize(width = 1180.dp, height = 540.dp, depth = 920.dp),
        resizeType = ContainerResizeType.ContentSize,
        worldScale = WorldScale.Fixed,
        enableMaterialBackground = false
    ) {
        PicoTheme {
            OrbRadarVolumeScreen(
                modifier = Modifier.windowConstraints(
                    width = 1180.dp,
                    height = 540.dp,
                    depth = 920.dp
                )
            )
        }
    }

    Stage(
        id = STAGE_MR_COMMAND_ID,
        immersion = Immersion(default = 0, min = 0, max = 100)
    ) {
        PicoTheme {
            MrCommandStageScreen()
        }
    }
}
