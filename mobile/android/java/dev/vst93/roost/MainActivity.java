package dev.vst93.roost;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Insets;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.util.Log;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;

import java.io.IOException;
import java.io.InputStream;

/**
 * roost on Android: one WebView, pointed at the web build that the APK carries
 * (docs/M9-D2.md).
 *
 * It has to go through a hub — a phone cannot reach the Hermes service on
 * another machine's loopback, and the web build has no direct-transport path by
 * design (docs/M3-H1.md §3.1, app/source_hermes_js.go). The Hub panel in the
 * app is where the URL and token go; nothing here guesses them.
 *
 * D0 applies to a phone too: no service, no background work, no writes outside
 * the WebView's own profile, and the process holds nothing open once the
 * activity is destroyed.
 */
public class MainActivity extends Activity {

	private static final String TAG = "roost";

	private AssetServer server;
	private WebView web;

	@Override
	protected void onCreate(Bundle saved) {
		super.onCreate(saved);

		server = new AssetServer(path -> getAssets().open("www" + path));
		String base;
		try {
			base = server.start();
		} catch (IOException e) {
			// No listener means no app; say so instead of showing a blank screen.
			Log.e(TAG, "could not start the asset server: " + e);
			finish();
			return;
		}
		Log.i(TAG, "serving the bundled web build at " + base);

		web = new WebView(this);
		// WebView devtools, for builds that are not a production "user" system
		// (an emulator image reports userdebug). It is how scripts/android-smoke.mjs
		// drives the real APK over adb — the only way to see what the WebView is
		// really doing without a screen — and it is reachable only through adb,
		// which a release phone does not hand out. On a user build it stays off
		// (M77-D9).
		if (!"user".equals(Build.TYPE)) {
			WebView.setWebContentsDebuggingEnabled(true);
		}

		WebSettings s = web.getSettings();
		s.setJavaScriptEnabled(true);
		s.setDomStorageEnabled(true); // the Hub URL and token live in localStorage
		s.setAllowFileAccess(false);
		s.setAllowContentAccess(false);
		s.setMediaPlaybackRequiresUserGesture(true);
		s.setCacheMode(WebSettings.LOAD_DEFAULT);

		web.setWebChromeClient(new WebChromeClient());
		web.setWebViewClient(new WebViewClient() {
			@Override
			public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
				Uri uri = request.getUrl();
				String scheme = uri.getScheme() == null ? "" : uri.getScheme();
				if (scheme.equals("http") || scheme.equals("https")) {
					if ("127.0.0.1".equals(uri.getHost())) {
						return false; // the bundle
					}
					// Anything else is a link the user tapped: hand it to the
					// system browser rather than navigating the app away.
					try {
						startActivity(new Intent(Intent.ACTION_VIEW, uri));
					} catch (Exception ignored) {
						// no browser installed; the tap does nothing, which is fine
					}
					return true;
				}
				return true; // file:, intent:, javascript: — never followed
			}
		});

		FrameLayout root = new FrameLayout(this);
		root.addView(web, FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT);
		// targetSdk 35 draws edge to edge, so the bars are padding, not a shrunken viewport.
		web.setOnApplyWindowInsetsListener((View v, WindowInsets insets) -> {
			int top, bottom;
			if (Build.VERSION.SDK_INT >= 30) {
				Insets bars = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
				top = bars.top;
				bottom = bars.bottom;
			} else {
				top = insets.getSystemWindowInsetTop();
				bottom = insets.getSystemWindowInsetBottom();
			}
			v.setPadding(0, top, 0, bottom);
			return insets;
		});
		setContentView(root);

		web.loadUrl(base);
	}

	@Override
	public void onBackPressed() {
		if (web != null && web.canGoBack()) {
			web.goBack();
			return;
		}
		super.onBackPressed();
	}

	@Override
	protected void onDestroy() {
		// Order matters: the WebView outlives the activity's window, and the
		// server must not be closed under a page that is still loading.
		if (web != null) {
			web.loadUrl("about:blank");
			web.stopLoading();
			web.destroy();
			web = null;
		}
		if (server != null) {
			server.stop();
			server = null;
		}
		super.onDestroy();
	}
}
