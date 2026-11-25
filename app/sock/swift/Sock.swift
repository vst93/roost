// roostsock on iOS and macOS: one JSON-RPC 2.0 call over a unix socket.
//
// This is the Swift twin of desktop/sock.c, and the macOS build uses this one
// only: on macOS a package's Swift runs and its C doesn't (docs/native.md). The
// C is a poll/read loop over AF_UNIX; Foundation has no unix-socket client, so
// this is the same loop through Darwin's own calls — the system's socket, not a
// reimplementation of one.
//
// What it owns is exactly what the C owns: one connection per call, opened,
// asked, answered, closed. Nothing is cached, no daemon is started, no file
// under a runtime's config is opened (D0 rules 1/6/7), and a call that fails
// says why instead of retrying. The JSON-RPC framing, the method names and the
// meaning of an error object all stay in the language (app/localherdr.asuka),
// which is why this file only moves one line in and one line out.
//
// Two things are worth stating because they are the reason this file is a
// twin rather than a rewrite:
//
//   * The messages are the C's. "cannot reach the socket at <path>: <errno>",
//     "timed out waiting for the answer", "the socket closed before an
//     answer", "reply too large" — the window shows this string, so a
//     divergent spelling here would be a bug only macOS sees.
//   * A cancelled call is CancellationError, which Asuka's host answers as
//     `cancelled` (NativeModules.swift: `e is CancellationError`), the same
//     fact the C reports with asuka_call_cancelled. The socket is shut down so
//     a blocked poll returns instead of running to its deadline.
import Asuka
import Foundation

#if canImport(Darwin)
import Darwin

/// The C's constants (desktop/sock.c). Repeated rather than derived: the two
/// sides must agree on a number, and a constant that reads "8 MiB" in both
/// files is the cheapest way to keep them agreeing.
private let defaultTimeoutMS = 10_000
private let maxReply = 8 << 20

/// A failed call, said with the C's words: the message is what the window
/// shows, so it is `errbuf`'s text and not a Swift error's description.
struct SockError: Error, LocalizedError {
    let message: String
    init(_ message: String) { self.message = message }
    var errorDescription: String? { message }
}

/// One call's socket and its cancel switch, shared between the thread doing
/// the blocking work and whichever task cancels it.
///
/// `@unchecked Sendable` with a lock rather than an actor: the worker blocks in
/// poll, and an actor would make the cancellation wait behind it — which is the
/// one moment it must not wait.
private final class Job: @unchecked Sendable {
    private let path: String
    private let line: String
    private let deadline: UInt64
    private let lock = NSLock()
    private var fd: Int32 = -1
    private var cancelled = false

    init(path: String, line: String, budgetMS: Int) {
        self.path = path
        self.line = line
        // The whole exchange, not each stage: sock.asuka says "bounds the whole
        // exchange", and a budget that quietly tripled would be a call that
        // outlives the one the caller set.
        self.deadline = DispatchTime.now().uptimeNanoseconds + UInt64(max(0, budgetMS)) * 1_000_000
    }

    /// Registers the socket, or closes it and reports the cancellation that
    /// arrived while it was being opened. Without this the cancel would land on
    /// nothing and the call would run to its deadline anyway.
    private func adopt(_ f: Int32) -> Bool {
        lock.lock()
        if cancelled { lock.unlock(); close(f); return false }
        fd = f
        lock.unlock()
        return true
    }

    private func drop() {
        lock.lock()
        let f = fd
        fd = -1
        lock.unlock()
        if f >= 0 { close(f) }
    }

    /// The caller's own cancellation (the view went away): the C's
    /// asuka_call_cancelled. shutdown, not close: the worker still owns the
    /// descriptor and closes it, so there is one closer.
    func cancel() {
        lock.lock()
        cancelled = true
        let f = fd
        lock.unlock()
        if f >= 0 { shutdown(f, SHUT_RDWR) }
    }

    private var isCancelled: Bool {
        lock.lock()
        defer { lock.unlock() }
        return cancelled
    }

    /// Milliseconds left before the deadline, or -1 once it has passed.
    private func remainingMS() -> Int32 {
        let now = DispatchTime.now().uptimeNanoseconds
        if now >= deadline { return -1 }
        return Int32(min((deadline - now) / 1_000_000, UInt64(Int32.max)))
    }

    private func fail(_ message: String) -> SockError { SockError(message) }

    private func errnoText() -> String { String(cString: strerror(errno)) }

    /// Waits until `events` is ready on `f`, or the deadline passes.
    /// 0 ready, -1 timeout, -2 cancelled, -3 poll failed.
    ///
    /// `events` is Int32, not Int16: on Darwin POLLIN and POLLOUT come in as
    /// Int32 and pollfd's field is Int16, so taking the narrow type would make
    /// every caller cast. The truncation is exact — poll's events are a small
    /// bitfield — and it happens once, here.
    private func wait(_ f: Int32, _ events: Int32) -> Int32 {
        if isCancelled { return -2 }
        let left = remainingMS()
        if left < 0 { return -1 }
        var p = pollfd(fd: f, events: Int16(truncatingIfNeeded: events), revents: 0)
        let ready = poll(&p, 1, left)
        if ready == 0 { return -1 }
        if ready < 0 {
            if errno == EINTR { return 0 }  // retried by the caller's loop
            return -3
        }
        return 0
    }

    /// Opens the socket, waiting for it: a socket file that exists but whose
    /// server is not accepting yet is the state right after a runtime starts,
    /// and the connect is the wait (desktop/sock.c connect_within).
    private func connect() throws -> Int32 {
        var sa = sockaddr_un()
        sa.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(path.utf8)
        let room = MemoryLayout.size(ofValue: sa.sun_path)
        guard bytes.count < room else {
            // The C's ENAMETOOLONG, spelled the same way so the message reads
            // the same on both sides.
            throw fail("cannot reach the socket at \(path): \(String(cString: strerror(ENAMETOOLONG)))")
        }
        withUnsafeMutableBytes(of: &sa.sun_path) { dst in
            dst.copyBytes(from: bytes)
            dst[bytes.count] = 0
        }

        let f = socket(AF_UNIX, SOCK_STREAM, 0)
        if f < 0 {
            throw fail("cannot reach the socket at \(path): \(errnoText())")
        }
        // A peer that closed first would otherwise raise SIGPIPE and take the
        // app with it. The C asks for MSG_NOSIGNAL per send; on Darwin the
        // socket itself carries the same promise.
        var noSignal: Int32 = 1
        _ = setsockopt(f, SOL_SOCKET, SO_NOSIGPIPE, &noSignal, socklen_t(MemoryLayout<Int32>.size))
        guard adopt(f) else { throw CancellationError() }

        // Non-blocking so a full backlog is a wait, not a hang.
        let flags = fcntl(f, F_GETFL, 0)
        if flags >= 0 { _ = fcntl(f, F_SETFL, flags | O_NONBLOCK) }

        let size = socklen_t(MemoryLayout<sockaddr_un>.size)
        let connected = withUnsafePointer(to: &sa) { ptr in
            // Darwin., not a bare connect: this type has its own connect()
            // method, and inside it the unqualified name is that method — which
            // the compiler reports as "use of 'connect' refers to instance
            // method rather than global function".
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { Darwin.connect(f, $0, size) }
        }
        if connected != 0 {
            guard errno == EINPROGRESS || errno == EAGAIN else {
                let text = errnoText()
                drop()
                throw fail("cannot reach the socket at \(path): \(text)")
            }
            switch wait(f, POLLOUT) {
            case 0: break
            case -2: drop(); throw CancellationError()
            case -1:
                drop()
                throw fail("cannot reach the socket at \(path): \(String(cString: strerror(ETIMEDOUT)))")
            default:
                let text = errnoText()
                drop()
                throw fail("cannot reach the socket at \(path): \(text)")
            }
            var err: Int32 = 0
            var len = socklen_t(MemoryLayout<Int32>.size)
            if getsockopt(f, SOL_SOCKET, SO_ERROR, &err, &len) != 0 || err != 0 {
                let text = err != 0 ? String(cString: strerror(err)) : errnoText()
                drop()
                throw fail("cannot reach the socket at \(path): \(text)")
            }
        }
        return f
    }

    /// Sends the whole line, or fails. A partial write on a local socket means
    /// the peer went away mid-line, which is not a reason to retry.
    private func writeAll(_ f: Int32) throws {
        var payload = Array(line.utf8)
        payload.append(0x0A)
        var sent = 0
        while sent < payload.count {
            let n = payload.withUnsafeBytes { buf in
                send(f, buf.baseAddress!.advanced(by: sent), payload.count - sent, 0)
            }
            if n > 0 { sent += n; continue }
            if n < 0 && errno == EINTR { continue }
            if n < 0 && (errno == EAGAIN || errno == EWOULDBLOCK) {
                switch wait(f, POLLOUT) {
                case 0: continue
                case -2: throw CancellationError()
                case -1: throw fail("write to \(path): \(String(cString: strerror(ETIMEDOUT)))")
                default: throw fail("write to \(path): \(errnoText())")
                }
            }
            throw fail("write to \(path): \(errnoText())")
        }
    }

    /// Reads until '\n' (or the peer closes), answering the bytes before it. One
    /// JSON-RPC reply is one line; anything after it belongs to another call
    /// this connection will never make, so it is dropped with the socket.
    private func readLine(_ f: Int32) throws -> String {
        var buf = [UInt8]()
        buf.reserveCapacity(4096)
        var chunk = [UInt8](repeating: 0, count: 4096)
        while true {
            switch wait(f, POLLIN) {
            case 0: break
            case -2: throw CancellationError()
            case -1: throw fail("timed out waiting for the answer")
            default: throw fail("poll: \(errnoText())")
            }
            let n = chunk.withUnsafeMutableBytes { buf in
                recv(f, buf.baseAddress, buf.count, 0)
            }
            if n == 0 { throw fail("the socket closed before an answer") }
            if n < 0 {
                if errno == EINTR || errno == EAGAIN || errno == EWOULDBLOCK { continue }
                throw fail("read: \(errnoText())")
            }
            buf.append(contentsOf: chunk[0..<n])
            if buf.count > maxReply { throw fail("reply too large") }
            if let nl = buf.firstIndex(of: 0x0A) {
                var end = nl
                // A '\r' would be framing noise to the JSON decoder; strip it.
                if end > 0 && buf[end - 1] == 0x0D { end -= 1 }
                return String(decoding: buf[0..<end], as: UTF8.self)
            }
        }
    }

    /// One call: connect, write the line, read one line, close. The descriptor
    /// is closed on every path, including the cancelled one.
    func run() throws -> String {
        if isCancelled { throw CancellationError() }
        let f = try connect()
        defer { drop() }
        try writeAll(f)
        return try readLine(f)
    }
}

#endif

final class SwiftSocket: Socket {
    /// One JSON-RPC 2.0 call: `line` in, the first line back out, without its
    /// newline. `timeout_ms` bounds the whole exchange (0: ten seconds).
    func call(path: String, line: String, timeout_ms: Int) async throws -> String {
        #if canImport(Darwin)
        let job = Job(path: path, line: line,
                      budgetMS: timeout_ms > 0 ? timeout_ms : defaultTimeoutMS)
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (k: CheckedContinuation<String, Error>) in
                // Off the cooperative pool on purpose: the work blocks in poll
                // for up to the budget, and a blocked cooperative thread is a
                // thread the rest of the app cannot use.
                DispatchQueue.global().async {
                    do { k.resume(returning: try job.run()) } catch { k.resume(throwing: error) }
                }
            }
        } onCancel: {
            job.cancel()
        }
        #else
        // herdr's Windows transport is a named pipe, which is a different API
        // with different framing. Saying so is the honest answer; pretending
        // with a TCP fallback would be a client that silently talks to nothing
        // (desktop/sock.c's _WIN32 branch says the same).
        _ = (path, line, timeout_ms)
        throw AsukaNativeError.unsupported("roostsock: this platform has no unix sockets")
        #endif
    }
}

func makeSocket() throws -> any Socket { SwiftSocket() }
