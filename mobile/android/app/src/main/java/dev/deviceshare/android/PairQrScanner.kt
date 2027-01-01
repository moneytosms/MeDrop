package dev.deviceshare.android

import android.Manifest
import android.content.pm.PackageManager
import android.util.Size
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.core.resolutionselector.ResolutionSelector
import androidx.camera.core.resolutionselector.ResolutionStrategy
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/**
 * Foreground-only camera scanner. Frames are decoded on this device with ZXing
 * and the result still goes through the shared pair-card parser; scanning never
 * grants trust. The camera is unbound when this leaves composition.
 */
@Composable
fun QrScannerPanel(
    onDecoded: (String) -> Unit,
    onError: (String) -> Unit,
    onCancel: () -> Unit,
    fallback: String = "Choose a QR PNG or paste the pairing card text instead.",
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    DisposableEffect(lifecycleOwner) {
        // Leaving the foreground closes the scanner even if recomposition is paused.
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_STOP) onCancel()
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }
    var granted by remember {
        mutableStateOf(ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) ==
            PackageManager.PERMISSION_GRANTED)
    }
    var asked by rememberSaveable { mutableStateOf(false) }
    val request = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { allowed ->
        granted = allowed
        if (!allowed) {
            onError("Camera permission was denied. $fallback")
        }
    }
    LaunchedEffect(Unit) {
        if (!granted && !asked) {
            asked = true
            request.launch(Manifest.permission.CAMERA)
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (granted) {
            CameraPreview(onDecoded = onDecoded, onFailure = onError)
            Text("Point the camera at the code on the other device.",
                style = MaterialTheme.typography.bodySmall)
        } else {
            Text("Camera access is off. $fallback",
                style = MaterialTheme.typography.bodySmall)
            TextButton(onClick = {
                asked = true
                request.launch(Manifest.permission.CAMERA)
            }) { Text("Allow camera") }
        }
        TextButton(onClick = onCancel) { Text("Close camera scanner") }
    }
}

@Composable
private fun CameraPreview(onDecoded: (String) -> Unit, onFailure: (String) -> Unit) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val previewView = remember {
        PreviewView(context).apply {
            scaleType = PreviewView.ScaleType.FILL_CENTER
            implementationMode = PreviewView.ImplementationMode.COMPATIBLE
        }
    }
    val executor = remember { Executors.newSingleThreadExecutor() }
    DisposableEffect(lifecycleOwner, previewView) {
        val decoded = AtomicBoolean(false)
        val disposed = AtomicBoolean(false)
        val future = ProcessCameraProvider.getInstance(context)
        val listener = Runnable {
            if (disposed.get()) return@Runnable
            try {
                val provider = future.get()
                val preview = Preview.Builder().build().also { it.setSurfaceProvider(previewView.surfaceProvider) }
                val analysis = ImageAnalysis.Builder()
                    .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                    // The default, 640x480, only reads a code held too close to focus on.
                    .setResolutionSelector(
                        ResolutionSelector.Builder().setResolutionStrategy(
                            ResolutionStrategy(Size(1920, 1440), ResolutionStrategy.FALLBACK_RULE_CLOSEST_LOWER_THEN_HIGHER),
                        ).build(),
                    )
                    .setOutputImageFormat(ImageAnalysis.OUTPUT_IMAGE_FORMAT_YUV_420_888)
                    .build()
                analysis.setAnalyzer(executor) { image ->
                    try {
                        if (!decoded.get() && !disposed.get()) {
                            val text = decodeFrame(image)
                            if (text != null && decoded.compareAndSet(false, true)) {
                                previewView.post { if (!disposed.get()) onDecoded(text) }
                            }
                        }
                    } finally {
                        image.close()
                    }
                }
                if (disposed.get()) return@Runnable
                provider.unbindAll()
                provider.bindToLifecycle(lifecycleOwner, CameraSelector.DEFAULT_BACK_CAMERA, preview, analysis)
            } catch (_: Exception) {
                if (!disposed.get()) {
                    onFailure("The camera could not start. Choose a QR PNG or paste the pairing card text instead.")
                }
            }
        }
        future.addListener(listener, ContextCompat.getMainExecutor(context))
        onDispose {
            disposed.set(true)
            decoded.set(true)
            if (future.isDone) runCatching { future.get().unbindAll() }
            executor.shutdown()
        }
    }
    AndroidView(
        factory = { previewView },
        modifier = Modifier.fillMaxWidth().height(360.dp)
            .semantics { contentDescription = "Camera viewfinder for a pairing QR code" },
    )
}

private fun decodeFrame(image: ImageProxy): String? {
    val plane = image.planes.firstOrNull() ?: return null
    val copy = plane.buffer.duplicate()
    copy.rewind()
    if (!copy.hasRemaining() || copy.remaining() > 16 * 1024 * 1024) return null
    val data = ByteArray(copy.remaining())
    copy.get(data)
    return try {
        PairQrFrame.decode(image.width, image.height, data, plane.rowStride, plane.pixelStride)
    } catch (_: Exception) {
        null
    }
}
