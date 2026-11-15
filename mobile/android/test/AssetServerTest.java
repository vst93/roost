import dev.vst93.roost.AssetServer;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/**
 * Runs {@link AssetServer} on a desktop JVM against a directory, so the code the
 * APK ships is exercised without a device (docs/M9-D2.md).
 *
 *   javac -d build/test-classes mobile/android/test/AssetServerTest.java \
 *         mobile/android/java/dev/vst93/roost/AssetServer.java
 *   java -cp build/test-classes AssetServerTest dist/web
 *
 * Every assertion is against a real request over a real socket. A blank line
 * printed at the end is the count that passed; the exit code is the verdict.
 */
public final class AssetServerTest {

	private static Path root;
	private static int port;
	private static int passed;
	private static final List<String> failed = new ArrayList<>();

	public static void main(String[] args) throws Exception {
		root = Paths.get(args.length > 0 ? args[0] : "dist/web");
		if (!Files.isDirectory(root)) {
			System.err.println("FAIL: no web build at " + root.toAbsolutePath());
			System.exit(2);
		}

		AssetServer server = new AssetServer(path -> {
			Path p = root.resolve(path.substring(1)).normalize();
			if (!p.startsWith(root.normalize())) {
				throw new IOException("outside the bundle: " + path);
			}
			return Files.newInputStream(p);
		}, 0);
		String base = server.start();
		port = server.port();
		System.out.println("serving " + root.toAbsolutePath() + " at " + base);

		try {
			index();
			wasm();
			head();
			cacheHeaders();
			missing();
			traversal();
			method();
			resolve();
		} finally {
			server.stop();
		}

		for (String f : failed) {
			System.out.println("  FAIL " + f);
		}
		System.out.println();
		System.out.println(passed + " passed, " + failed.size() + " failed");
		System.exit(failed.isEmpty() ? 0 : 1);
	}

	private static void index() throws IOException {
		Reply r = get("GET / HTTP/1.1");
		check("GET / is 200", r.status == 200);
		check("GET / is html", r.header("content-type").startsWith("text/html"));
		check("GET / is index.html", r.text().toLowerCase(Locale.ROOT).contains("<!doctype html"));
		check("GET / names the app", r.text().contains("roost"));

		Reply direct = get("GET /index.html HTTP/1.1");
		check("GET /index.html matches /", direct.body.length == r.body.length);
	}

	private static void wasm() throws IOException {
		String name = null;
		try (var files = Files.list(root)) {
			name = files.filter(p -> p.getFileName().toString().endsWith(".wasm"))
					.map(p -> p.getFileName().toString()).findFirst().orElse(null);
		}
		check("the build has a .wasm", name != null);
		if (name == null) {
			return;
		}
		Reply r = get("GET /" + name + " HTTP/1.1");
		check("wasm is 200", r.status == 200);
		check("wasm is application/wasm", r.header("content-type").equals("application/wasm"));
		check("wasm keeps its length", r.body.length == (int) Files.size(root.resolve(name)));
		check("wasm is immutable", r.header("cache-control").contains("immutable"));
		check("wasm starts with \\0asm", r.body.length > 4 && r.body[0] == 0 && r.body[1] == 'a'
				&& r.body[2] == 's' && r.body[3] == 'm');
	}

	private static void head() throws IOException {
		Reply r = get("HEAD /index.html HTTP/1.1");
		check("HEAD is 200", r.status == 200);
		check("HEAD has no body", r.body.length == 0);
		check("HEAD still reports a length", r.header("content-length") != "");
	}

	private static void cacheHeaders() throws IOException {
		Reply r = get("GET /index.html HTTP/1.1");
		check("index is no-cache", r.header("cache-control").equals("no-cache"));
		check("COOP is same-origin", r.header("cross-origin-opener-policy").equals("same-origin"));
		check("COEP is require-corp", r.header("cross-origin-embedder-policy").equals("require-corp"));
		check("nosniff is set", r.header("x-content-type-options").equals("nosniff"));
	}

	private static void missing() throws IOException {
		Reply r = get("GET /nope.js HTTP/1.1");
		check("missing is 404", r.status == 404);
	}

	private static void traversal() throws IOException {
		String[] bad = {
				"GET /../../etc/passwd HTTP/1.1",
				"GET /%2e%2e/%2e%2e/etc/passwd HTTP/1.1",
				"GET /..%2f..%2fetc%2fpasswd HTTP/1.1",
				"GET /asuka/../../../../etc/passwd HTTP/1.1",
				"GET /index.html%00.png HTTP/1.1",
				"GET /index.html\\..\\..\\passwd HTTP/1.1",
		};
		for (String req : bad) {
			Reply r = get(req);
			check("refused: " + req, r.status == 404 && !r.text().contains("root:"));
		}
	}

	private static void method() throws IOException {
		Reply r = get("POST /index.html HTTP/1.1");
		check("POST is 405", r.status == 405);
		check("405 says what is allowed", r.header("allow").equals("GET, HEAD"));
	}

	private static void resolve() {
		check("resolve root", "/index.html".equals(AssetServer.resolve("/")));
		check("resolve query", "/index.html".equals(AssetServer.resolve("/index.html?v=3")));
		check("resolve rejects ..", AssetServer.resolve("/../x") == null);
		check("resolve rejects a file-relative path", AssetServer.resolve("index.html") == null);
	}

	private static void check(String what, boolean ok) {
		if (ok) {
			passed++;
			System.out.println("  ok   " + what);
		} else {
			failed.add(what);
		}
	}

	private static Reply get(String requestLine) throws IOException {
		try (Socket s = new Socket("127.0.0.1", port)) {
			s.setSoTimeout(15_000);
			OutputStream out = s.getOutputStream();
			out.write((requestLine + "\r\nHost: 127.0.0.1\r\n\r\n").getBytes(StandardCharsets.ISO_8859_1));
			out.flush();
			return Reply.parse(s.getInputStream());
		}
	}

	private static final class Reply {
		int status;
		String raw = "";
		final java.util.Map<String, String> headers = new java.util.HashMap<>();
		byte[] body = new byte[0];

		static Reply parse(InputStream in) throws IOException {
			ByteArrayOutputStream all = new ByteArrayOutputStream();
			byte[] buf = new byte[16 * 1024];
			int n;
			while ((n = in.read(buf)) > 0) {
				all.write(buf, 0, n);
			}
			byte[] bytes = all.toByteArray();
			Reply r = new Reply();
			int split = -1;
			for (int i = 0; i + 3 < bytes.length; i++) {
				if (bytes[i] == '\r' && bytes[i + 1] == '\n' && bytes[i + 2] == '\r' && bytes[i + 3] == '\n') {
					split = i;
					break;
				}
			}
			if (split < 0) {
				r.raw = new String(bytes, StandardCharsets.ISO_8859_1);
				return r;
			}
			String head = new String(bytes, 0, split, StandardCharsets.ISO_8859_1);
			String[] lines = head.split("\r\n");
			String[] first = lines[0].split(" ");
			r.status = first.length > 1 ? Integer.parseInt(first[1]) : 0;
			for (int i = 1; i < lines.length; i++) {
				int colon = lines[i].indexOf(':');
				if (colon > 0) {
					r.headers.put(lines[i].substring(0, colon).trim().toLowerCase(Locale.ROOT),
							lines[i].substring(colon + 1).trim());
				}
			}
			r.body = new byte[bytes.length - split - 4];
			System.arraycopy(bytes, split + 4, r.body, 0, r.body.length);
			return r;
		}

		String header(String name) {
			String v = headers.get(name);
			return v == null ? "" : v;
		}

		String text() {
			return new String(body, StandardCharsets.UTF_8);
		}
	}
}
