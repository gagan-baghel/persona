package persona.spatialcockpit

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.w3c.dom.Element

/** PICO OS 6.3 crashes at launch unless the app and its launcher activity use the translucent Theme.SpatialApp. */
class ManifestThemeTest {
    private val androidNs = "http://schemas.android.com/apk/res/android"
    private val manifest = ResourceFiles.xml("AndroidManifest.xml")
    private val application = manifest.getElementsByTagName("application").item(0) as Element

    private fun activities(): List<Element> {
        val nodes = application.getElementsByTagName("activity")
        return (0 until nodes.length).map { nodes.item(it) as Element }
    }

    @Test
    fun applicationAndEveryActivityUseTheSpatialTheme() {
        assertEquals("@style/Theme.SpatialApp", application.getAttributeNS(androidNs, "theme"))
        for (activity in activities()) {
            assertEquals(activity.getAttributeNS(androidNs, "name"), "@style/Theme.SpatialApp", activity.getAttributeNS(androidNs, "theme"))
        }
    }

    @Test
    fun spatialThemeIsTranslucentWithoutTitleBar() {
        val styles = ResourceFiles.xml("res/values/themes.xml").getElementsByTagName("style")
        val spatial = (0 until styles.length).map { styles.item(it) as Element }.single { it.getAttribute("name") == "Theme.SpatialApp" }
        assertEquals("android:Theme.Translucent.NoTitleBar.Fullscreen", spatial.getAttribute("parent"))
    }

    @Test
    fun launcherIsTheSpatialLaunchActivityWithTheDefaultWindow() {
        val launcher = activities().single { it.getElementsByTagName("category").let { c ->
            (0 until c.length).any { i -> (c.item(i) as Element).getAttributeNS(androidNs, "name") == "android.intent.category.LAUNCHER" }
        } }
        assertEquals(".app.LaunchActivity", launcher.getAttributeNS(androidNs, "name"))
        val meta = launcher.getElementsByTagName("meta-data").let { m ->
            (0 until m.length).associate { i ->
                val e = m.item(i) as Element
                e.getAttributeNS(androidNs, "name") to e.getAttributeNS(androidNs, "value")
            }
        }
        assertEquals("Default", meta["pico.spatial.windowcontainer.id"])
        assertEquals("1280x860", meta["pico.spatial.windowcontainer.defaultsize"])

        val source = File(ResourceFiles.mainDir, "kotlin/persona/spatialcockpit/app/LaunchActivity.kt").readText()
        assertTrue(source.contains(": SpatialLaunchActivity()"))
    }

    @Test
    fun applicationClassStartsTheSpatialApp() {
        assertEquals(".app.SpatialCockpitApplication", application.getAttributeNS(androidNs, "name"))
        assertEquals("false", application.getAttributeNS(androidNs, "allowBackup"))
    }
}
