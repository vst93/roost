// roostnet on iOS and macOS: URLSession, the system's own client (its proxies,
// its trusted certificates).
//
// This is the Swift twin of desktop/net_linux.c + desktop/request_linux.c, and
// the macOS build uses this one only: on macOS a package's Swift runs and its C
// doesn't (docs/native.md). Every route, header, timeout and error identifier
// below is the C's, on purpose — the window above this package cannot tell which
// side answered it, and an error identifier is a word the UI shows and switches
// on (app/app.asuka, app/approvals.asuka). A divergent spelling here would be a
// bug that only macOS sees.
//
// Two behaviours are worth stating outright because they are the reason this
// package exists at all (net.asuka's first line):
//
//   * Redirects are refused. URLSession follows up to seven of them by default,
//     and a redirect carries the Authorization header to a host of the server's
//     choosing. The delegate below answers nil, so the 3xx is the answer — the
//     same as curl's FOLLOWLOCATION=0.
//   * A failed call is an identifier, never a URL or a credential. NetError's
//     description is exactly the C's `result.error` word, because that string
//     travels to the window as the message.
import Asuka
import Dispatch
import Foundation

// The C's constants (desktop/request_linux.c). They are repeated here rather
// than derived: the two sides must agree on a number, and a constant that reads
// "4 MiB" in both files is the cheapest way to keep them agreeing.
private let bodyLimit = 4 * 1024 * 1024
private let textLimit = 1024 * 1024
private let searchTextLimit = 4096
private let sendGraceMS = 15_000
private let sendTimeoutMaxMS = 3_600_000
private let eventMinMS = 500
private let eventIdleMS = 2000
private let eventWaitMaxMS = 60_000
private let defaultTimeoutMS = 10_000

/// A call that will not be made, said the way the C says it: the identifier
/// alone. Asuka turns a thrown error's description into the message the app
/// reads, and the app switches on these words.
struct NetError: Error, LocalizedError {
    let message: String
    init(_ message: String) { self.message = message }
    var errorDescription: String? { message }
}

/// One call's arguments: the C's `call_args`, with the same meanings. Empty
/// strings stand in for the C's NULL where the distinction does not matter
/// (agent, cwd); `token` is optional because /healthz carries no credential at
/// all, and that difference is the point of the route.
private struct Call {
    enum Kind {
        case sessions, transcript, health, send, agents, events, approvals
        case approve, interrupt, clarify, value, screen, keys, search, create
    }
    let kind: Kind
    let base: String
    var token: String? = nil
    var agent: String = ""
    var id: String = ""
    var text: String = ""
    var choice: String = ""
    var keys: String = ""
    var cwd: String = ""
    var timeoutMS: Int = 0
    var lastID: Int = 0
    var waitMS: Int = 0
    var lines: Int = 0
    var limit: Int = 0
}

final class SwiftTransport: Transport {
    func sessions(base: String, token: String) async throws -> Response {
        try await exchange(Call(kind: .sessions, base: base, token: token))
    }

    func transcript(base: String, token: String, agent: String, id: String) async throws -> Response {
        try await exchange(Call(kind: .transcript, base: base, token: token, agent: agent, id: id))
    }

    /// The public liveness probe: /healthz, and no credential — the one route
    /// that must work while the token is the thing that is wrong.
    func health(base: String) async throws -> Response {
        try await exchange(Call(kind: .health, base: base))
    }

    func send(base: String, token: String, agent: String, id: String, text: String, timeout_ms: Int) async throws -> Response {
        try await exchange(Call(kind: .send, base: base, token: token, agent: agent, id: id, text: text, timeoutMS: timeout_ms))
    }

    func agents(base: String, token: String) async throws -> Response {
        try await exchange(Call(kind: .agents, base: base, token: token))
    }

    /// One batch of the feed: a connection that ends at `wait_ms` or at the
    /// first frame boundary after half a second, whichever comes first. The C
    /// clamps the wait here (500 ms … 60 s) and so does this.
    func events(base: String, token: String, last_id: Int, wait_ms: Int) async throws -> Response {
        var wait = wait_ms
        if wait < eventMinMS { wait = eventMinMS }
        if wait > eventWaitMaxMS { wait = eventWaitMaxMS }
        return try await exchange(Call(kind: .events, base: base, token: token,
                                      lastID: last_id < 0 ? 0 : last_id, waitMS: wait))
    }

    func approvals(base: String, token: String) async throws -> Response {
        try await exchange(Call(kind: .approvals, base: base, token: token))
    }

    func approve(base: String, token: String, id: String, choice: String) async throws -> Response {
        try await exchange(Call(kind: .approve, base: base, token: token, id: id, choice: choice))
    }

    func interrupt(base: String, token: String, id: String) async throws -> Response {
        try await exchange(Call(kind: .interrupt, base: base, token: token, id: id))
    }

    func clarify(base: String, token: String, id: String, answers: String) async throws -> Response {
        try await exchange(Call(kind: .clarify, base: base, token: token, id: id, text: answers))
    }

    func value(base: String, token: String, id: String, text: String) async throws -> Response {
        try await exchange(Call(kind: .value, base: base, token: token, id: id, text: text))
    }

    func screen(base: String, token: String, agent: String, id: String, lines: Int) async throws -> Response {
        try await exchange(Call(kind: .screen, base: base, token: token, agent: agent, id: id,
                                lines: lines < 0 ? 0 : lines))
    }

    func keys(base: String, token: String, agent: String, id: String, text: String, keys: String) async throws -> Response {
        try await exchange(Call(kind: .keys, base: base, token: token, agent: agent, id: id,
                                text: text, keys: keys))
    }

    func search(base: String, token: String, agent: String, query: String, limit: Int) async throws -> Response {
        try await exchange(Call(kind: .search, base: base, token: token, agent: agent,
                                text: query, limit: limit < 0 ? 0 : limit))
    }

    func create(base: String, token: String, agent: String, cwd: String, text: String, timeout_ms: Int) async throws -> Response {
        try await exchange(Call(kind: .create, base: base, token: token, agent: agent,
                                text: text, cwd: cwd, timeoutMS: timeout_ms))
    }
}

// MARK: - Building the request

/// What `exchange` needs to make one call: the request as URLSession wants it,
/// the budget, and whether this is a feed batch (which changes what "the
/// connection ended" means).
private struct Plan {
    let request: URLRequest
    let events: Bool
    let budget: TimeInterval
}

/// The URL, the headers and the body of one call — or the identifier of the
/// reason there isn't one. This is the C's `exchange()` up to
/// `curl_easy_perform`, and the checks are in the C's order so that a call with
/// two problems reports the same one on both sides.
private func plan(_ c: Call) throws -> Plan {
    // curl_url's own limits, and the parts that make a base address something
    // other than an address: a query or a fragment in it would be silently
    // replaced, and userinfo would be a credential this package did not ask for.
    guard c.base.utf8.count <= 8192 else { throw NetError("invalid_url") }
    guard let comps = URLComponents(string: c.base) else { throw NetError("invalid_url") }
    guard comps.user == nil, comps.password == nil,
          comps.query == nil, comps.fragment == nil else { throw NetError("invalid_url") }
    guard let scheme = comps.scheme?.lowercased(), !scheme.isEmpty,
          let host = comps.host, !host.isEmpty else { throw NetError("invalid_url") }
    // Plain http is for a hub on this machine only: a token over a network in
    // the clear is worse than no token at all.
    let local = host == "127.0.0.1" || host == "::1" || host == "[::1]"
    if scheme != "https" && !(scheme == "http" && local) { throw NetError("invalid_url") }
    // percentEncodedPath, not path: the base is used as it was written, and a
    // path that arrived encoded must not be decoded and re-encoded differently.
    var path = comps.percentEncodedPath
    while path.hasSuffix("/") { path.removeLast() }
    guard path.utf8.count <= 8192 else { throw NetError("invalid_url") }

    var endpoint = path
    var query = ""
    var payload: String? = nil

    switch c.kind {
    case .health:
        // The public liveness probe: /healthz, no credential.
        endpoint += "/healthz"
    case .sessions:
        endpoint += "/api/v1/sessions"
        query = "limit=0"
    case .agents:
        endpoint += "/api/v1/agents"
    case .events:
        endpoint += "/api/v1/events"
    case .approvals:
        endpoint += "/api/v1/approvals"
    case .search:
        // The agent's own index, read through the hub. A named channel is the
        // hub's mounted route; "" is the primary, whose route is the bare one.
        if !c.agent.isEmpty {
            guard segmentOK(c.agent) else { throw NetError("invalid_target") }
            endpoint += "/api/v1/agents/\(escape(c.agent))/search"
        } else {
            endpoint += "/api/v1/search"
        }
        // The query is a person's words: trimmed, and refused when empty rather
        // than sent as a request the hub can only answer 400 to.
        let q = trim(c.text)
        guard !q.isEmpty, q.utf8.count <= searchTextLimit else { throw NetError("invalid_text") }
        query = "q=\(escape(q))&limit=\(c.limit > 0 ? c.limit : 0)"
    case .screen:
        guard segmentOK(c.agent), segmentOK(c.id) else { throw NetError("invalid_target") }
        endpoint += "/api/v1/agents/\(escape(c.agent))/sessions/\(escape(c.id))/screen"
        if c.lines > 0 { query = "lines=\(c.lines)" }
    case .keys:
        guard segmentOK(c.agent), segmentOK(c.id) else { throw NetError("invalid_target") }
        endpoint += "/api/v1/agents/\(escape(c.agent))/sessions/\(escape(c.id))/keys"
        // The key list is a JSON array of the runtime's own short names, built
        // by the window. Anything else is a client bug the hub would answer 400
        // to; refusing it here keeps the error stable.
        guard keysOK(c.keys) else { throw NetError("invalid_keys") }
        // The C reports a too-long text under the same identifier: the body's
        // shape was the last thing checked, so that is what it names.
        guard c.text.utf8.count <= textLimit else { throw NetError("invalid_keys") }
        // Neither half is not a keystroke: a button that sent this would look
        // like it typed something when it did not.
        guard !c.text.isEmpty || c.keys != "[]" else { throw NetError("invalid_keys") }
        payload = "{\"text\":\"\(jsonEscape(c.text))\",\"keys\":\(c.keys)}"
    case .interrupt:
        guard segmentOK(c.id) else { throw NetError("invalid_target") }
        endpoint += "/api/v1/sessions/\(escape(c.id))/interrupt"
        // POST with an empty body: the route rejects a GET with 405, and this
        // write carries no text — it makes the agent stop.
        payload = ""
    case .clarify, .value:
        guard segmentOK(c.id) else { throw NetError("invalid_target") }
        endpoint += "/api/v1/approvals/\(escape(c.id))"
        if c.kind == .clarify {
            // The window builds this object (app/approve `answerBody`); a list,
            // a string or an empty body is a client bug.
            guard answersOK(c.text) else { throw NetError("invalid_answers") }
            payload = "{\"answers\":\(c.text)}"
        } else {
            // An empty value already means "skip" on the wire, so a caller
            // sending one is answering nothing: refuse it instead of sending a
            // skip the person never chose.
            guard !c.text.isEmpty, c.text.utf8.count <= textLimit else { throw NetError("invalid_text") }
            payload = "{\"value\":\"\(jsonEscape(c.text))\"}"
        }
    case .approve:
        guard segmentOK(c.id) else { throw NetError("invalid_target") }
        guard choiceOK(c.choice) else { throw NetError("invalid_choice") }
        endpoint += "/api/v1/approvals/\(escape(c.id))"
        payload = "{\"choice\":\"\(c.choice)\"}"
    case .create:
        // A new conversation: the one write whose target is a channel, not a
        // session, so there is no id half to the address.
        if !c.agent.isEmpty {
            guard segmentOK(c.agent) else { throw NetError("invalid_target") }
            endpoint += "/api/v1/agents/\(escape(c.agent))/sessions"
        } else {
            endpoint += "/api/v1/sessions"
        }
        guard c.timeoutMS > 0, c.timeoutMS <= sendTimeoutMaxMS else { throw NetError("invalid_timeout") }
        // The first message is what makes this a conversation.
        guard !c.text.isEmpty, c.text.utf8.count <= textLimit else { throw NetError("invalid_text") }
        query = "timeout_ms=\(c.timeoutMS)"
        if !c.cwd.isEmpty {
            guard c.cwd.utf8.count <= textLimit else { throw NetError("invalid_target") }
            payload = "{\"cwd\":\"\(jsonEscape(c.cwd))\",\"text\":\"\(jsonEscape(c.text))\"}"
        } else {
            payload = "{\"text\":\"\(jsonEscape(c.text))\"}"
        }
    case .transcript:
        guard segmentOK(c.agent), segmentOK(c.id) else { throw NetError("invalid_target") }
        endpoint += "/api/v1/agents/\(escape(c.agent))/sessions/\(escape(c.id))/transcript"
        query = "limit=0&expand=1"
    case .send:
        guard segmentOK(c.agent), segmentOK(c.id) else { throw NetError("invalid_target") }
        guard c.timeoutMS > 0, c.timeoutMS <= sendTimeoutMaxMS else { throw NetError("invalid_timeout") }
        // An empty prompt is not a turn: the hub trims and answers 400, so
        // refusing here costs nothing and keeps the identifier stable.
        guard !c.text.isEmpty, c.text.utf8.count <= textLimit else { throw NetError("invalid_text") }
        endpoint += "/api/v1/agents/\(escape(c.agent))/sessions/\(escape(c.id))/send"
        query = "timeout_ms=\(c.timeoutMS)"
        payload = "{\"text\":\"\(jsonEscape(c.text))\"}"
    }

    // The authority, spelled back from the parts: an IPv6 host loses its
    // brackets in URLComponents, and a URL without them is not the same URL.
    var authority = host
    if host.contains(":") && !host.hasPrefix("[") { authority = "[\(host)]" }
    if let port = comps.port { authority += ":\(port)" }
    var urlString = "\(scheme)://\(authority)\(endpoint)"
    if !query.isEmpty { urlString += "?\(query)" }
    guard let url = URL(string: urlString) else { throw NetError("invalid_url") }

    var request = URLRequest(url: url)
    if let token = c.token {
        // A token with a space or a newline in it is not a token: it would
        // either break the header or smuggle a second one.
        guard !token.isEmpty, token.utf8.count <= 8192,
              token.utf8.allSatisfy({ $0 > 32 && $0 < 127 }) else { throw NetError("invalid_token") }
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    }
    if let payload {
        request.httpMethod = "POST"
        request.httpBody = Data(payload.utf8)
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
    }
    if c.kind == .events {
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        // The header, not ?last_id=: a header does not put the resume point in
        // a URL a proxy logs.
        if c.lastID > 0 {
            request.setValue("\(c.lastID)", forHTTPHeaderField: "Last-Event-ID")
        }
    }

    // The C's CURLOPT_TIMEOUT_MS. A send waits for a whole turn, so its budget
    // is the turn's own plus the time the answer takes to travel: anything
    // shorter reports "timeout" for a turn that is still running (M163-A7).
    let budgetMS: Int
    switch c.kind {
    case .send, .create: budgetMS = c.timeoutMS + sendGraceMS
    case .events: budgetMS = c.waitMS
    default: budgetMS = defaultTimeoutMS
    }
    return Plan(request: request, events: c.kind == .events,
                budget: TimeInterval(budgetMS) / 1000)
}

// MARK: - The shapes the C refuses before a request is made

/// A path segment that may go in a route. The hub rejects the same shapes
/// (internal/hub splitPath), so a client that sent one would only learn about
/// it from a 400.
private func segmentOK(_ part: String) -> Bool {
    let bytes = Array(part.utf8)
    guard !bytes.isEmpty, bytes.count <= 2048 else { return false }
    if part == "." || part == ".." { return false }
    for b in bytes {
        if b < 32 || b == 127 || b == UInt8(ascii: "/") || b == UInt8(ascii: "\\") { return false }
    }
    return true
}

/// The protocol's own answer set (internal/agent Approver). A fifth label is a
/// client bug, and the hub would answer 400 for it.
private func choiceOK(_ choice: String) -> Bool {
    choice == "once" || choice == "session" || choice == "always" || choice == "deny"
}

/// A clarify body's payload: a JSON object and nothing else.
private func answersOK(_ answers: String) -> Bool {
    let n = answers.utf8.count
    guard n >= 3, n <= textLimit else { return false }
    return answers.hasPrefix("{") && answers.hasSuffix("}")
}

/// A keystroke body's key list: a JSON array of short names and nothing else.
/// The window builds it from the closed set the runtime accepts.
private func keysOK(_ keys: String) -> Bool {
    let bytes = Array(keys.utf8)
    guard bytes.count >= 2, bytes.count <= 256 else { return false }
    guard bytes.first == UInt8(ascii: "["), bytes.last == UInt8(ascii: "]") else { return false }
    for b in bytes.dropFirst().dropLast() {
        if b == UInt8(ascii: "\"") || b == UInt8(ascii: ",") || b == UInt8(ascii: " ") { continue }
        if b >= UInt8(ascii: "a") && b <= UInt8(ascii: "z") { continue }
        if b >= UInt8(ascii: "0") && b <= UInt8(ascii: "9") { continue }
        if b == UInt8(ascii: "+") || b == UInt8(ascii: "-") || b == UInt8(ascii: "_") { continue }
        return false
    }
    return true
}

/// curl_easy_escape's alphabet: everything outside the unreserved set becomes
/// %XX, byte by byte. Spelled out rather than left to
/// `addingPercentEncoding`, whose allowed sets differ from curl's — a space is
/// "%20" in both, but "+" and "~" are not, and a search box is where those show
/// up.
private func escape(_ s: String) -> String {
    var out = [UInt8]()
    out.reserveCapacity(s.utf8.count * 3)
    let hex = Array("0123456789ABCDEF".utf8)
    for b in s.utf8 {
        let unreserved = (b >= 0x41 && b <= 0x5A) || (b >= 0x61 && b <= 0x7A)
            || (b >= 0x30 && b <= 0x39)
            || b == 0x2D || b == 0x2E || b == 0x5F || b == 0x7E
        if unreserved {
            out.append(b)
        } else {
            out.append(UInt8(ascii: "%"))
            out.append(hex[Int(b >> 4)])
            out.append(hex[Int(b & 0x0F)])
        }
    }
    return String(decoding: out, as: UTF8.self)
}

/// The C's json_escape: quote, backslash, the three named escapes, \u00XX for
/// the rest of the control range, and UTF-8 through untouched.
private func jsonEscape(_ s: String) -> String {
    var out = [UInt8]()
    out.reserveCapacity(s.utf8.count + 16)
    let hex = Array("0123456789abcdef".utf8)
    for b in s.utf8 {
        switch b {
        case UInt8(ascii: "\""): out += Array("\\\"".utf8)
        case UInt8(ascii: "\\"): out += Array("\\\\".utf8)
        case 0x0A: out += Array("\\n".utf8)
        case 0x0D: out += Array("\\r".utf8)
        case 0x09: out += Array("\\t".utf8)
        default:
            if b < 0x20 {
                // \u00XX, in the C's lower-case hex.
                out += Array("\\u00".utf8)
                out.append(hex[Int(b >> 4)])
                out.append(hex[Int(b & 0x0F)])
            } else {
                // A byte above 0x7F is one byte of a UTF-8 sequence, and it
                // goes out as itself: JSON's body is UTF-8, so the sequence is
                // whole again on the other side. Building this a Character at a
                // time would read each byte as Latin-1 and split the sequence.
                out.append(b)
            }
        }
    }
    return String(decoding: out, as: UTF8.self)
}

/// The C's trim for a search query: spaces, tabs, newlines and returns, and
/// only those (the hub trims with strings.TrimSpace, which is close enough that
/// an empty-after-trim query is empty on both sides).
private func trim(_ s: String) -> String {
    var bytes = Array(s.utf8)
    while let f = bytes.first, f == 0x20 || f == 0x09 || f == 0x0A || f == 0x0D { bytes.removeFirst() }
    while let l = bytes.last, l == 0x20 || l == 0x09 || l == 0x0A || l == 0x0D { bytes.removeLast() }
    return String(decoding: bytes, as: UTF8.self)
}

// MARK: - One exchange

/// One call: the C's `curl_easy_perform` and the error mapping under it.
private func exchange(_ c: Call) async throws -> Response {
    let p = try plan(c)

    let job = Job(events: p.events)
    let config = URLSessionConfiguration.ephemeral
    // The total budget is the C's CURLOPT_TIMEOUT_MS, exactly. The per-request
    // interval is the same number on purpose: URLSession's shorter of the two
    // wins, and a turn that is thinking produces no bytes for a while — an
    // idle timeout under the turn's budget would report "timeout" for a turn
    // that is still running, which is the lie this package exists to avoid.
    config.timeoutIntervalForResource = p.budget
    config.timeoutIntervalForRequest = p.budget
    // No cookies and no cache: roost keeps nothing but its settings file (D0
    // rule 1), and a hub's answers are not cacheable anyway.
    config.httpCookieAcceptPolicy = .never
    config.httpShouldSetCookies = false
    config.urlCache = nil
    let session = URLSession(configuration: config, delegate: job, delegateQueue: nil)
    defer { session.finishTasksAndInvalidate() }

    let task = session.dataTask(with: p.request)
    return try await withTaskCancellationHandler {
        try await withCheckedThrowingContinuation { (k: CheckedContinuation<Response, Error>) in
            job.attach(k, task: task)
            task.resume()
        }
    } onCancel: {
        job.callerCancelled()
    }
}

/// The delegate that makes one call: the status as it arrives, the body as it
/// comes (so a feed batch can end at a frame boundary instead of at its
/// deadline), and the answer once.
///
/// `@unchecked Sendable` with a lock rather than an actor: the delegate methods
/// are called on URLSession's own queue, the cancellation handler on whichever
/// thread cancels the task, and the continuation must be resumed exactly once
/// from one of them.
private final class Job: NSObject, URLSessionDataDelegate, @unchecked Sendable {
    let events: Bool
    private let lock = NSLock()
    private var body = Data()
    private var oversized = false
    private var boundary = false
    private var cancelledByCaller = false
    private var status = 0
    private var finished = false
    private var continuation: CheckedContinuation<Response, Error>?
    private let started = DispatchTime.now().uptimeNanoseconds
    private var task: URLSessionDataTask?

    init(events: Bool) { self.events = events }

    /// Hands the delegate its continuation and its task. A cancellation that
    /// arrived before this point (the view went away while the request was being
    /// built) is applied here, after the task exists: otherwise the cancel
    /// would land on nothing and the call would run to completion anyway.
    func attach(_ k: CheckedContinuation<Response, Error>, task: URLSessionDataTask) {
        lock.lock()
        continuation = k
        self.task = task
        let already = cancelledByCaller
        lock.unlock()
        if already { task.cancel() }
    }

    /// The caller's own cancellation (the window closed, the view went away):
    /// the C's `asuka_call_cancelled`, answered as "cancelled" rather than as a
    /// failure to reach the hub.
    func callerCancelled() {
        lock.lock()
        cancelledByCaller = true
        let t = task
        lock.unlock()
        t?.cancel()
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask,
                    didReceive response: URLResponse,
                    completionHandler: @escaping (URLSession.ResponseDisposition) -> Void) {
        if let http = response as? HTTPURLResponse {
            lock.lock()
            status = http.statusCode
            lock.unlock()
        }
        completionHandler(.allow)
    }

    /// Refused, not followed: a redirect would carry the Authorization header
    /// to a host the person never named. Answering nil leaves the 3xx as the
    /// response, which is what curl does with FOLLOWLOCATION=0.
    func urlSession(_ session: URLSession, task: URLSessionTask,
                    willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest,
                    completionHandler: @escaping (URLRequest?) -> Void) {
        lock.lock()
        status = response.statusCode
        lock.unlock()
        completionHandler(nil)
    }

    func urlSession(_ session: URLSession, dataTask: URLSessionDataTask, didReceive data: Data) {
        lock.lock()
        if oversized { lock.unlock(); return }
        if body.count + data.count > bodyLimit {
            oversized = true
            lock.unlock()
            dataTask.cancel()
            return
        }
        body.append(data)
        let done = events && atBoundary()
        if done { boundary = true }
        lock.unlock()
        // A batch ends at a frame boundary, never inside one: the caller parses
        // whole frames and resumes after the last id it got.
        if done { dataTask.cancel() }
    }

    /// The C's `receive()` test, in the same order: a blank line, a `data:`
    /// line somewhere before it (the hub's preamble ends with a blank line too,
    /// and ending there throws away the replay one write behind it), the
    /// minimum window, and either enough bytes to be worth it or the idle
    /// window — a connection that carries only pings should end at its
    /// deadline, not sit open.
    private func atBoundary() -> Bool {
        guard body.count > 3 else { return false }
        let tail = body.suffix(2)
        guard tail == Data([0x0A, 0x0A]) else { return false }
        guard body.range(of: Data("data:".utf8)) != nil else { return false }
        let elapsedMS = Int((DispatchTime.now().uptimeNanoseconds - started) / 1_000_000)
        guard elapsedMS >= eventMinMS else { return false }
        return body.count > 64 || elapsedMS >= eventIdleMS
    }

    func urlSession(_ session: URLSession, task: URLSessionTask, didCompleteWithError error: Error?) {
        lock.lock()
        guard !finished else { lock.unlock(); return }
        finished = true
        let k = continuation
        continuation = nil
        let snapshot = Snapshot(status: status, body: body, oversized: oversized,
                                boundary: boundary, cancelled: cancelledByCaller)
        lock.unlock()

        let answer = Self.answer(snapshot, events: events, error: error)
        switch answer {
        case .success(let r): k?.resume(returning: r)
        case .failure(let e): k?.resume(throwing: e)
        }
    }

    private struct Snapshot {
        let status: Int
        let body: Data
        let oversized: Bool
        let boundary: Bool
        let cancelled: Bool
    }

    private enum Answer {
        case success(Response)
        case failure(NetError)
    }

    /// The C's error mapping, branch for branch. The order matters: a feed
    /// batch that ended at its deadline or at a boundary answered 200 long
    /// before, and calling that a failure would throw away frames the caller
    /// would otherwise have to be sent again.
    private static func answer(_ s: Snapshot, events: Bool, error: Error?) -> Answer {
        let body = String(decoding: s.body, as: UTF8.self)
        if error == nil {
            return .success(Response(status: s.status, body: body))
        }
        let url = error as? URLError
        let timedOut = url?.code == .timedOut
        let cancelled = url?.code == .cancelled
        if events && s.status == 200 && (timedOut || (cancelled && s.boundary)) {
            // The deadline, or the boundary that ended the batch early, is how
            // a batch ends. What arrived is the answer.
            return .success(Response(status: s.status, body: body))
        }
        if events && s.status == 200 && !s.body.isEmpty && !s.oversized {
            // The connection died mid-stream (a proxy, a hub restart). Every
            // complete frame in it is still a frame: reporting this as
            // "unreachable" would throw them away and look like a hub that
            // cannot be reached.
            return .success(Response(status: s.status, body: body))
        }
        if s.oversized { return .failure(NetError("too_large")) }
        if s.cancelled { return .failure(NetError("cancelled")) }
        if timedOut { return .failure(NetError("timeout")) }
        return .failure(NetError("unreachable"))
    }
}

func makeTransport() throws -> any Transport { SwiftTransport() }
