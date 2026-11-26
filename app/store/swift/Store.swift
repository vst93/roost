// roost's settings file on iOS and macOS: the same document roostd reads
// ($HOME/Library/Application Support/roost/settings.json), written whole and
// atomically with mode 0600.
//
// This is the Swift twin of desktop/store.c, and the macOS build uses this one
// only: on macOS a package's Swift runs and its C doesn't (docs/native.md).
// Everything below answers the same three questions the C answers, the same
// way, because both sides must write the file roostd's os.UserConfigDir()
// finds — one Save is visible to both.
//
// Why not std/store (docs/ASUKA-V2.md §3): it writes through umask, so a token
// kept there is 0644 — readable by every user on the machine. This file is the
// one place roost writes anything (D0 rule 1), so it sets the mode itself, and
// it reports a refused write instead of pretending it saved.
import Asuka
import Foundation
#if canImport(Darwin)
import Darwin
#endif

/// The path the C's `settings_path()` computes, spelled the same way:
/// `$HOME` and a literal suffix.
///
/// Deliberately *not* FileManager's applicationSupportDirectory: that answers
/// the container of a sandboxed app, and could answer something else again on
/// a future OS. roostd asks Go for the same string on the same machine, so the
/// two have to agree on the literal, not on two libraries' readings of it.
private func settingsPath() -> String? {
    guard let home = ProcessInfo.processInfo.environment["HOME"], !home.isEmpty else { return nil }
    return "\(home)/Library/Application Support/roost/settings.json"
}

/// Everything up to the last separator: the directory settings.json lives in.
private func settingsDir(_ path: String) -> String {
    guard let slash = path.lastIndex(of: "/"), slash != path.startIndex else { return "." }
    return String(path[path.startIndex..<slash])
}

final class SwiftStore: Store {
    /// Only a missing file is unconfigured; empty/unreadable files must block saves.
    func load() throws -> String {
        guard let path = settingsPath() else { throw StoreError("settings.json: no config directory") }
        let data: Data
        do {
            data = try Data(contentsOf: URL(fileURLWithPath: path))
        } catch {
            let ns = error as NSError
            if ns.domain == NSCocoaErrorDomain && ns.code == NSFileReadNoSuchFileError { return "" }
            throw StoreError("settings.json: \(reason(error))")
        }
        guard !data.isEmpty else { throw StoreError("settings.json: empty document") }
        return String(decoding: data, as: UTF8.self)
    }

    /// Where the file is, absolute: `$HOME/Library/Application Support/roost/
    /// settings.json`. "" when there is no HOME to build it from, as the C
    /// answers "" rather than a path it cannot vouch for.
    func path() throws -> String {
        settingsPath() ?? ""
    }

    /// Writes text as the whole file: directory 0700, temp file 0600, fsync,
    /// rename, chmod 0600. A rename is what makes a half-written file
    /// impossible: a reader sees the old document or the new one, never a
    /// truncated token.
    func save(text: String) throws {
        guard let path = settingsPath() else {
            throw StoreError("settings.json: no config directory")
        }
        let dir = settingsDir(path)
        do {
            try FileManager.default.createDirectory(
                atPath: dir, withIntermediateDirectories: true)
            // The C's make_dir() makes each directory it creates 0700, and the
            // one that matters is this one: the token is one level down. Say it
            // outright rather than relying on FileManager's umask, which would
            // leave a directory an existing backup tool could have widened.
            try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: dir)
        } catch {
            throw StoreError("\(dir): \(reason(error))")
        }

        // 0600 from the first byte: the token is in this file.
        let tmp = path + ".tmp"
        let fd = open(tmp, O_WRONLY | O_CREAT | O_TRUNC, 0o600)
        guard fd >= 0 else {
            throw StoreError("\(path): \(reason(errno))")
        }
        var ok = true
        var failure: Int32 = 0
        let bytes = Array(text.utf8)
        var written = 0
        while ok && written < bytes.count {
            // withUnsafeBufferPointer, not withUnsafeBytes: an Array's bytes
            // accessor comes from Foundation's ContiguousBytes, and this file
            // compiles without a platform in mind.
            let n = bytes.withUnsafeBufferPointer { buf -> Int in
                let base = buf.baseAddress!.advanced(by: written)
                return write(fd, base, bytes.count - written)
            }
            if n <= 0 {
                failure = errno
                ok = false
            } else {
                written += n
            }
        }
        if ok && fsync(fd) != 0 {
            failure = errno
            ok = false
        }
        if close(fd) != 0 && ok {
            failure = errno
            ok = false
        }
        if ok && rename(tmp, path) != 0 {
            failure = errno
            ok = false
        }
        // rename keeps the temp file's mode; say it out loud in case an editor
        // (or a backup tool) recreated it with something wider.
        if ok && chmod(path, 0o600) != 0 {
            failure = errno
            ok = false
        }
        if !ok {
            unlink(tmp)
            throw StoreError("\(path): \(reason(failure))")
        }
    }
}

/// What went wrong, in the shape the C reports it: `<what the C reports>: <the
/// system's reason>`. Asuka turns a thrown error's description into the message
/// the app shows, so the person reads the path and strerror's words, not
/// "The operation couldn't be completed".
struct StoreError: Error, LocalizedError {
    let message: String
    init(_ message: String) { self.message = message }
    var errorDescription: String? { message }
}

/// strerror's words for an errno, and for a Cocoa error (a directory that
/// could not be made comes back as one), so a refusal reads the same on both
/// sides of this package.
private func reason(_ code: Int32) -> String {
    // strerror's signature is optional in Swift; it never answers nil in
    // practice, but a force-unwrap in an error path is how a real error becomes
    // a crash.
    guard let words = strerror(code) else { return "errno \(code)" }
    return String(cString: words)
}

private func reason(_ error: Error) -> String {
    let ns = error as NSError
    if ns.domain == NSPOSIXErrorDomain {
        return reason(Int32(ns.code))
    }
    return ns.localizedDescription
}

func makeStore() throws -> any Store { SwiftStore() }
