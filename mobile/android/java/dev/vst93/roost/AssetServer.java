package dev.vst93.roost;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Serves the bundled web app to the WebView over {@code http://127.0.0.1:<port>}.
 *
 * Why a socket instead of WebViewClient.shouldInterceptRequest (docs/M9-D2.md):
 * the web build is the one that was actually tested in a real browser, and it
 * wants what a host gives it — an {@code application/wasm} content type, a
 * service worker, and a secure context. Loopback is a secure context; an
 * intercepted synthetic scheme cannot host a service worker at all. So the
 * APK carries a tiny static file server rather than a second flavour of the
 * client.
 *
 * No {@code android.*} import on purpose: the same class runs on a desktop JVM,
 * which is how {@code mobile/android/test/AssetServerTest.java} checks it
 * without a device.
 */
public final class AssetServer {

	/** Where the bytes come from: the APK's assets on device, a directory in the JVM test. */
	public interface Source {
		/** @param path a resolved absolute path such as {@code /index.html} */
		InputStream open(String path) throws IOException;
	}

	/** A fixed port so the WebView's origin — and therefore the hub's --allow-origin — is stable. */
	public static final int DEFAULT_PORT = 47810;

	private final Source source;
	private final int wantPort;

	private ServerSocket socket;
	private ExecutorService pool;
	private Thread accept;
	private volatile boolean closed;

	public AssetServer(Source source) {
		this(source, DEFAULT_PORT);
	}

	public AssetServer(Source source, int port) {
		this.source = source;
		this.wantPort = port;
	}

	/** Binds and starts accepting. Returns the base URL, with the trailing slash. */
	public String start() throws IOException {
		ServerSocket ss = new ServerSocket();
		ss.setReuseAddress(true);
		try {
			ss.bind(new InetSocketAddress(InetAddress.getByName("127.0.0.1"), wantPort), 16);
		} catch (IOException taken) {
			// The fixed port is a preference, not a requirement (another app may
			// hold it). The fallback keeps the app usable; the origin just changes.
			ss.bind(new InetSocketAddress(InetAddress.getByName("127.0.0.1"), 0), 16);
		}
		socket = ss;
		pool = Executors.newCachedThreadPool(r -> {
			Thread t = new Thread(r, "roost-http");
			t.setDaemon(true);
			return t;
		});
		accept = new Thread(this::acceptLoop, "roost-accept");
		accept.setDaemon(true);
		accept.start();
		return "http://127.0.0.1:" + ss.getLocalPort() + "/";
	}

	public int port() {
		ServerSocket ss = socket;
		return ss == null ? -1 : ss.getLocalPort();
	}

	/** Stops the loop and closes the listening socket. Idempotent. */
	public void stop() {
		closed = true;
		ServerSocket ss = socket;
		socket = null;
		if (ss != null) {
			try {
				ss.close();
			} catch (IOException ignored) {
				// closing a listener that is already gone is not an error here
			}
		}
		if (pool != null) {
			pool.shutdownNow();
			pool = null;
		}
		Thread t = accept;
		accept = null;
		if (t != null) {
			t.interrupt();
		}
	}

	private void acceptLoop() {
		while (!closed) {
			ServerSocket ss = socket;
			if (ss == null) {
				return;
			}
			Socket conn;
			try {
				conn = ss.accept();
			} catch (IOException e) {
				return; // stop() closed the socket
			}
			ExecutorService p = pool;
			if (p == null) {
				closeQuietly(conn);
				return;
			}
			p.execute(() -> handle(conn));
		}
	}

	private void handle(Socket conn) {
		try (Socket c = conn) {
			c.setSoTimeout(10_000);
			InputStream in = new BufferedInputStream(c.getInputStream());
			OutputStream out = c.getOutputStream();

			String request = readLine(in);
			if (request == null || request.isEmpty()) {
				return;
			}
			while (true) { // drain the headers; nothing here needs them
				String line = readLine(in);
				if (line == null || line.isEmpty()) {
					break;
				}
			}

			String[] parts = request.split(" ");
			if (parts.length < 2) {
						write(out, 400, "text/plain; charset=utf-8", bytes("bad request\n"), false, false);
				return;
			}
			String method = parts[0].toUpperCase(Locale.ROOT);
			boolean head = method.equals("HEAD");
			if (!method.equals("GET") && !head) {
				write(out, 405, "text/plain; charset=utf-8", bytes("method not allowed\n"), false, false);
				return;
			}

			String path = resolve(parts[1]);
			if (path == null) {
				write(out, 404, "text/plain; charset=utf-8", bytes("not found\n"), false, false);
				return;
			}

			byte[] body;
			try (InputStream f = source.open(path)) {
				body = readAll(f);
			} catch (IOException missing) {
				write(out, 404, "text/plain; charset=utf-8", bytes("not found: " + path + "\n"), false, false);
				return;
			}
			write(out, 200, contentType(path), body, cacheable(path), head);
		} catch (IOException ignored) {
			// a WebView that navigated away mid-response is normal
		}
	}

	/**
	 * Turns a request target into an asset path, or null when it must not be
	 * served. Everything is refused rather than normalised: a bundle served to a
	 * WebView never asks for {@code ..}, so a request that does is an attempt.
	 */
	public static String resolve(String target) {
		if (target == null || target.isEmpty()) {
			return null;
		}
		int cut = target.indexOf('?');
		if (cut >= 0) {
			target = target.substring(0, cut);
		}
		cut = target.indexOf('#');
		if (cut >= 0) {
			target = target.substring(0, cut);
		}
		String decoded = percentDecode(target);
		if (decoded == null || !decoded.startsWith("/")) {
			return null;
		}
		if (decoded.indexOf('\0') >= 0 || decoded.indexOf('\\') >= 0) {
			return null;
		}
		for (String seg : decoded.split("/")) {
			if (seg.equals("..") || seg.equals(".")) {
				return null;
			}
		}
		if (decoded.endsWith("/")) {
			return decoded + "index.html";
		}
		return decoded;
	}

	private static String percentDecode(String s) {
		ByteArrayOutputStream out = new ByteArrayOutputStream(s.length());
		for (int i = 0; i < s.length(); i++) {
			char ch = s.charAt(i);
			if (ch == '%') {
				if (i + 2 >= s.length()) {
					return null;
				}
				int hi = hex(s.charAt(i + 1));
				int lo = hex(s.charAt(i + 2));
				if (hi < 0 || lo < 0) {
					return null;
				}
				out.write((hi << 4) | lo);
				i += 2;
			} else {
				out.write(ch & 0xff); // the app's paths are ASCII
			}
		}
		return new String(out.toByteArray(), StandardCharsets.UTF_8);
	}

	private static int hex(char c) {
		if (c >= '0' && c <= '9') {
			return c - '0';
		}
		if (c >= 'a' && c <= 'f') {
			return c - 'a' + 10;
		}
		if (c >= 'A' && c <= 'F') {
			return c - 'A' + 10;
		}
		return -1;
	}

	private static final Map<String, String> TYPES = new HashMap<>();

	static {
		TYPES.put("html", "text/html; charset=utf-8");
		TYPES.put("js", "text/javascript; charset=utf-8");
		TYPES.put("mjs", "text/javascript; charset=utf-8");
		TYPES.put("css", "text/css; charset=utf-8");
		TYPES.put("json", "application/json; charset=utf-8");
		TYPES.put("map", "application/json; charset=utf-8");
		TYPES.put("webmanifest", "application/manifest+json; charset=utf-8");
		TYPES.put("wasm", "application/wasm");
		TYPES.put("txt", "text/plain; charset=utf-8");
		TYPES.put("svg", "image/svg+xml");
		TYPES.put("png", "image/png");
		TYPES.put("jpg", "image/jpeg");
		TYPES.put("ico", "image/x-icon");
		TYPES.put("woff2", "font/woff2");
		TYPES.put("ttf", "font/ttf");
		TYPES.put("gz", "application/gzip");
	}

	static String contentType(String path) {
		int dot = path.lastIndexOf('.');
		String ext = dot < 0 ? "" : path.substring(dot + 1).toLowerCase(Locale.ROOT);
		String t = TYPES.get(ext);
		return t == null ? "application/octet-stream" : t;
	}

	/** The hashed names the build emits are immutable; the entry points are not. */
	static boolean cacheable(String path) {
		String[] parts = path.split("/");
		String last = parts[parts.length - 1];
		if (last.equals("index.html") || last.equals("version.json") || last.equals("manifest.webmanifest")) {
			return false;
		}
		return path.contains("/asuka/") || path.contains(".wasm") || last.startsWith("sw.");
	}

	private void write(OutputStream out, int code, String type, byte[] body, boolean cacheable, boolean head)
			throws IOException {
		StringBuilder h = new StringBuilder(320);
		h.append("HTTP/1.1 ").append(code).append(' ').append(reason(code)).append("\r\n");
		h.append("Content-Type: ").append(type).append("\r\n");
		h.append("Content-Length: ").append(body.length).append("\r\n");
		h.append("Cache-Control: ").append(cacheable ? "public, max-age=31536000, immutable" : "no-cache")
				.append("\r\n");
		// Cross-origin isolation, exactly as dist/web/_headers asks a static host
		// for it. Everything here is same-origin, so COEP needs no CORP on top.
		h.append("Cross-Origin-Opener-Policy: same-origin\r\n");
		h.append("Cross-Origin-Embedder-Policy: require-corp\r\n");
		h.append("Cross-Origin-Resource-Policy: same-origin\r\n");
		h.append("X-Content-Type-Options: nosniff\r\n");
		if (code == 405) {
			h.append("Allow: GET, HEAD\r\n");
		}
		h.append("Connection: close\r\n\r\n");
		out.write(h.toString().getBytes(StandardCharsets.ISO_8859_1));
		if (!head) {
			out.write(body);
		}
		out.flush();
	}

	private static String reason(int code) {
		switch (code) {
			case 200:
				return "OK";
			case 400:
				return "Bad Request";
			case 404:
				return "Not Found";
			case 405:
				return "Method Not Allowed";
			default:
				return "Error";
		}
	}

	private static byte[] bytes(String s) {
		return s.getBytes(StandardCharsets.UTF_8);
	}

	private static byte[] readAll(InputStream in) throws IOException {
		ByteArrayOutputStream out = new ByteArrayOutputStream(64 * 1024);
		byte[] buf = new byte[32 * 1024];
		int n;
		while ((n = in.read(buf)) > 0) {
			out.write(buf, 0, n);
		}
		return out.toByteArray();
	}

	private static String readLine(InputStream in) throws IOException {
		ByteArrayOutputStream line = new ByteArrayOutputStream(128);
		int c;
		while ((c = in.read()) >= 0) {
			if (c == '\n') {
				break;
			}
			if (c != '\r') {
				line.write(c);
			}
			if (line.size() > 8 * 1024) {
				return null; // a header nobody sent; bail out rather than grow
			}
		}
		if (c < 0 && line.size() == 0) {
			return null;
		}
		return new String(line.toByteArray(), StandardCharsets.ISO_8859_1);
	}

	private static void closeQuietly(Socket s) {
		try {
			s.close();
		} catch (IOException ignored) {
			// nothing to do
		}
	}
}
