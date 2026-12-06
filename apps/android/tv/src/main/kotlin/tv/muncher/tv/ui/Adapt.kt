package tv.muncher.tv.ui

import android.app.UiModeManager
import android.content.Context
import android.content.pm.PackageManager
import android.content.res.Configuration
import androidx.compose.runtime.staticCompositionLocalOf

/**
 * One app for TVs, phones and tablets: how it looks here. A TV gets the remote's layout (the
 * rail that opens on focus, fixed 960 × 540 dp screens); everything else the touch layout, in
 * either orientation, with a bottom bar on narrow screens and a side rail on wide ones.
 */
data class Adapt(val tv: Boolean, val widthDp: Int, val heightDp: Int) {
    val touch: Boolean get() = !tv
    /** A phone held upright (or a narrow window): one column, the bottom bar. */
    val compact: Boolean get() = !tv && widthDp < 600
}

val LocalAdapt = staticCompositionLocalOf { Adapt(tv = true, widthDp = 960, heightDp = 540) }

/** A television: Android TV or Google TV, by its UI mode, or anything with the TV launcher. */
fun Context.isTelevision(): Boolean {
    val ui = getSystemService(Context.UI_MODE_SERVICE) as? UiModeManager
    return ui?.currentModeType == Configuration.UI_MODE_TYPE_TELEVISION ||
        packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK)
}
