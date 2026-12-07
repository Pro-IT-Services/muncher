package tv.muncher.tv.ui

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.tv.material3.Text
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import okhttp3.HttpUrl
import tv.muncher.core.api.ApiException
import tv.muncher.core.api.DeviceCode
import tv.muncher.core.api.MuncherClient
import tv.muncher.core.api.SignedIn
import tv.muncher.tv.R
import tv.muncher.tv.Session
import tv.muncher.tv.graph
import java.io.IOException

private sealed interface Step {
    data object Server : Step
    data class Code(val server: HttpUrl, val code: DeviceCode) : Step
    data class Password(val server: HttpUrl) : Step
}

/**
 * Sign in: type the server's address, then approve the code shown here on another device
 * (`/link` on the server, or scan the QR code), or type a user name and password.
 */
@Composable
fun SignInScreen(onSignedIn: () -> Unit) {
    val graph = LocalContext.current.graph
    val scope = rememberCoroutineScope()
    var step by remember { mutableStateOf<Step>(Step.Server) }
    // Sent back here because the account must turn on two-factor sign-in first: say so.
    var error by remember { mutableStateOf(if (graph.twoFactorSetupNeeded.value) TWO_FACTOR_SETUP else "") }
    LaunchedEffect(Unit) { graph.twoFactorSetupNeeded.value = false }
    /** The account has two-factor sign-in: the password step asks for its code too. */
    var needCode by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var address by remember { mutableStateOf("") }
    LaunchedEffect(Unit) { address = graph.lastServer().removeSuffix("/") }
    val adapt = LocalAdapt.current
    val device = if (adapt.tv) "TV" else "device"

    /**
     * Keeps the sign-in, unless the account must turn on two-factor sign-in first: then nothing
     * would work, so it signs out again and says what to do. False then.
     */
    suspend fun finish(server: HttpUrl, signed: SignedIn): Boolean {
        val client = graph.client(server, signed.token)
        val mustSetUp = signed.needsTwoFactorSetup || try {
            client.me().mustSetUpTwoFactor
        } catch (e: ApiException) {
            e.code == "2fa_setup_required"
        } catch (_: IOException) {
            false
        }
        graph.twoFactorSetupNeeded.value = false
        if (mustSetUp) {
            runCatching { client.signOut() }
            error = TWO_FACTOR_SETUP
            return false
        }
        val user = signed.user
        graph.saveSession(Session(server, signed.token, user?.displayName?.ifEmpty { user.username } ?: ""))
        onSignedIn()
        return true
    }

    fun startCode(server: HttpUrl) {
        scope.launch {
            try {
                step = Step.Code(server, graph.client(server).startDeviceSignIn(graph.deviceInfo()))
                error = ""
                needCode = false
            } catch (e: IOException) {
                error = "Can't reach Muncher. Check the network."
            }
        }
    }

    fun connect() {
        val server = MuncherClient.parseServer(address)
        if (server == null) {
            error = "That doesn't look like an address. Type it the way you open Muncher in a browser, for example 192.168.1.20:8080."
            return
        }
        busy = true
        error = ""
        scope.launch {
            try {
                val client = graph.client(server)
                val info = client.systemInfo()
                if (info.mode == "setup") {
                    error = "This Muncher is not set up yet. Finish the setup in a browser first."
                } else {
                    step = Step.Code(server, client.startDeviceSignIn(graph.deviceInfo()))
                }
            } catch (e: IOException) {
                error = "Can't reach Muncher at ${server.host}:${server.port}. Check the address and that this $device is on the same network."
            } finally {
                busy = false
            }
        }
    }

    val frame = if (adapt.tv) Modifier.padding(horizontal = 88.dp, vertical = 56.dp)
        else Modifier.verticalScroll(rememberScrollState()).padding(horizontal = if (adapt.compact) 24.dp else 56.dp, vertical = 24.dp)
    Box(Modifier.fillMaxSize().background(M.Ground).then(frame)) {
        when (val s = step) {
            Step.Server -> ServerStep(address, { address = it }, busy, error, ::connect)
            is Step.Code -> CodeStep(
                s.server, s.code, error,
                onNewCode = { scope.launch { runCatching { step = Step.Code(s.server, graph.client(s.server).startDeviceSignIn(graph.deviceInfo())) } } },
                onApproved = { scope.launch { if (!finish(s.server, it)) step = Step.Server } },
                onDeclined = { error = it; step = Step.Server },
                onPassword = { error = ""; needCode = false; step = Step.Password(s.server) },
                onChangeServer = { error = ""; step = Step.Server },
            )
            is Step.Password -> PasswordStep(
                error, busy, needCode,
                onSubmit = { user, pass, code ->
                    busy = true
                    error = ""
                    scope.launch {
                        try {
                            finish(s.server, graph.client(s.server).signIn(user, pass, graph.deviceInfo(), code.takeIf { needCode }))
                        } catch (e: ApiException) {
                            error = when (e.code) {
                                // Name and password were right: ask for the second factor, keeping them.
                                "totp_required" -> { needCode = true; "" }
                                "totp_invalid" -> "That code is wrong or was used already."
                                "totp_unreadable" -> e.message ?: "Signing in failed."
                                "2fa_setup_required" -> TWO_FACTOR_SETUP
                                else -> if (e.status == 401) "The user name or password is wrong." else e.message ?: "Signing in failed."
                            }
                        } catch (e: IOException) {
                            error = "Can't reach Muncher. Check the network."
                        } finally {
                            busy = false
                        }
                    }
                },
                onUseCode = { startCode(s.server) },
                onBack = { error = ""; needCode = false; step = Step.Server },
            )
        }
    }
}

private const val TWO_FACTOR_SETUP = "This account needs two-factor sign-in. Turn it on in Muncher's web app, then sign in again."

@Composable
private fun Logo() {
    Image(painterResource(R.drawable.ic_monogram), contentDescription = "Muncher", modifier = Modifier.size(48.dp))
}

@Composable
private fun ServerStep(address: String, onChange: (String) -> Unit, busy: Boolean, error: String, onConnect: () -> Unit) {
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) { focus.requestFocus() }
    Column(Modifier.widthIn(max = 520.dp).padding(top = 40.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
        Logo()
        Text("Sign in to Muncher", style = Type.title.copy(fontSize = 36.sp, lineHeight = 40.sp))
        Text("Type the address you open Muncher with in a browser.", style = Type.body)
        Field(address, onChange, "192.168.1.20:8080", Modifier.focusRequester(focus), keyboard = KeyboardType.Uri, onDone = onConnect)
        if (error.isNotEmpty()) Text(error, style = Type.body.copy(color = M.Error))
        MButton(if (busy) "Connecting…" else "Continue", onConnect, large = true)
    }
}

@Composable
private fun CodeStep(
    server: HttpUrl,
    code: DeviceCode,
    error: String,
    onNewCode: () -> Unit,
    onApproved: (SignedIn) -> Unit,
    onDeclined: (String) -> Unit,
    onPassword: () -> Unit,
    onChangeServer: () -> Unit,
) {
    val graph = LocalContext.current.graph
    LaunchedEffect(code.deviceCode) {
        val client = graph.client(server)
        val until = System.currentTimeMillis() + code.expiresIn * 1000L
        while (System.currentTimeMillis() < until) {
            delay(code.interval.coerceAtLeast(2) * 1000L)
            try {
                val signed = client.pollDeviceSignIn(code.deviceCode)
                if (signed != null) { onApproved(signed); return@LaunchedEffect }
            } catch (e: ApiException) {
                when (e.code) {
                    "access_denied" -> { onDeclined("The sign-in was declined."); return@LaunchedEffect }
                    "expired_token" -> break
                    else -> { onDeclined(e.message ?: "Signing in failed."); return@LaunchedEffect }
                }
            } catch (_: IOException) {
                // Keep trying: the network may come back.
            }
        }
        onNewCode()
    }
    val linkHost = server.toString().removeSuffix("/").removePrefix("http://").removePrefix("https://")
    val qr = remember(code.userCode) { qrBitmap(server.resolve("${code.verificationPath}?code=${code.userCode}")?.toString() ?: server.toString()) }
    val adapt = LocalAdapt.current

    // Side by side on a TV; one under the other on a phone held upright.
    val stacked = adapt.compact
    val layout: @Composable (@Composable () -> Unit) -> Unit = { parts ->
        if (stacked) Column(verticalArrangement = Arrangement.spacedBy(24.dp)) { parts() }
        else Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) { parts() }
    }
    layout {
        Column(Modifier.widthIn(max = 470.dp).padding(top = if (stacked) 8.dp else 28.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
            Logo()
            Text("Sign in to Muncher", style = Type.title.copy(fontSize = 36.sp, lineHeight = 40.sp))
            Text("1  On ${if (adapt.tv) "your phone or computer" else "another device, or in a browser here"}, open $linkHost${code.verificationPath}", style = Type.body)
            Text("2  Sign in there if you are asked to", style = Type.body)
            Text("3  Enter this code", style = Type.body)
            // The boxes share the width, at most 44 dp each, so all eight fit on a narrow phone.
            Row(Modifier.widthIn(max = 404.dp).fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                code.userCode.forEach { ch ->
                    if (ch == '-') {
                        Spacer(Modifier.width(10.dp))
                    } else {
                        Box(
                            Modifier.weight(1f).height(56.dp).clip(RoundedCornerShape(9.dp)).background(M.Surface).border(1.dp, M.Line, RoundedCornerShape(9.dp)),
                            contentAlignment = Alignment.Center,
                        ) { Text(ch.toString(), style = Type.title.copy(fontSize = 30.sp, lineHeight = 32.sp, color = M.Accent)) }
                    }
                }
            }
            Text("This ${if (adapt.tv) "TV" else "device"} signs in by itself once you approve it.", style = Type.caption)
            if (error.isNotEmpty()) Text(error, style = Type.body.copy(color = M.Error))
            Spacer(Modifier.height(8.dp))
            FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                MButton("Use a password instead", onPassword)
                MButton("Change server", onChangeServer)
            }
        }
        Column(Modifier.padding(top = if (stacked) 0.dp else 70.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(Modifier.size(210.dp).clip(RoundedCornerShape(14.dp)).background(M.Paper).padding(14.dp)) {
                Image(qr.asImageBitmap(), contentDescription = "QR code that opens the sign-in page with this code", modifier = Modifier.fillMaxSize())
            }
            Text(if (adapt.tv) "Or scan this with your phone." else "Or scan this with another phone.", style = Type.body)
        }
    }
}

@Composable
private fun PasswordStep(
    error: String,
    busy: Boolean,
    needCode: Boolean,
    onSubmit: (user: String, pass: String, code: String) -> Unit,
    onUseCode: () -> Unit,
    onBack: () -> Unit,
) {
    var user by remember { mutableStateOf("") }
    var pass by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    val focus = remember { FocusRequester() }
    val codeFocus = remember { FocusRequester() }
    LaunchedEffect(Unit) { focus.requestFocus() }
    // Asked for the second factor: the name and password stay, the code field takes focus.
    LaunchedEffect(needCode) { if (needCode) { code = ""; runCatching { codeFocus.requestFocus() } } }
    Column(Modifier.widthIn(max = 520.dp).padding(top = 40.dp), verticalArrangement = Arrangement.spacedBy(14.dp)) {
        Logo()
        Text("Sign in with a password", style = Type.title.copy(fontSize = 36.sp, lineHeight = 40.sp))
        Field(user, { user = it }, "User name", Modifier.focusRequester(focus))
        Field(pass, { pass = it }, "Password", secret = true, onDone = { onSubmit(user, pass, code) })
        if (needCode) {
            Text("Code from your authenticator app, or a recovery code", style = Type.body)
            Field(code, { code = it }, "123456", Modifier.focusRequester(codeFocus), keyboard = KeyboardType.Ascii, onDone = { onSubmit(user, pass, code) })
        }
        if (error.isNotEmpty()) Text(error, style = Type.body.copy(color = M.Error))
        FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            MButton(if (busy) "Signing in…" else "Sign in", { onSubmit(user, pass, code) }, large = true)
            MButton("Back", onBack, large = true)
        }
        if (needCode) MButton("Or sign in with a code from another device instead", onUseCode)
    }
}

@Composable
private fun Field(
    value: String,
    onChange: (String) -> Unit,
    placeholder: String,
    modifier: Modifier = Modifier,
    keyboard: KeyboardType = KeyboardType.Text,
    secret: Boolean = false,
    onDone: () -> Unit = {},
) {
    var focused by remember { mutableStateOf(false) }
    BasicTextField(
        value = value,
        onValueChange = onChange,
        singleLine = true,
        textStyle = Type.body.copy(color = M.Paper, fontSize = 17.sp, fontWeight = FontWeight.Medium),
        cursorBrush = SolidColor(M.Accent),
        visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
        keyboardOptions = KeyboardOptions(keyboardType = if (secret) KeyboardType.Password else keyboard, imeAction = ImeAction.Done),
        keyboardActions = KeyboardActions(onDone = { onDone() }),
        modifier = modifier.onFocusChanged { focused = it.isFocused },
        decorationBox = { inner ->
            Box(
                Modifier.widthIn(max = 460.dp).fillMaxWidth().clip(RoundedCornerShape(10.dp)).background(M.Raised)
                    .border(if (focused) 2.dp else 1.dp, if (focused) M.Accent else M.Line, RoundedCornerShape(10.dp))
                    .padding(horizontal = 16.dp, vertical = 12.dp),
            ) {
                if (value.isEmpty()) Text(placeholder, style = Type.body.copy(color = M.Quiet, fontSize = 17.sp))
                inner()
            }
        },
    )
}

private fun qrBitmap(text: String, size: Int = 360): Bitmap {
    val matrix = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, size, size, mapOf(EncodeHintType.MARGIN to 0))
    val pixels = IntArray(size * size) { i -> if (matrix[i % size, i / size]) 0xFF0A0C26.toInt() else 0xFFEEF0F3.toInt() }
    return Bitmap.createBitmap(pixels, size, size, Bitmap.Config.ARGB_8888)
}
