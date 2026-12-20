import Darwin
import Foundation

enum UnixSocketError: Error, LocalizedError {
    case pathTooLong(String, Int)
    case unsafeRuntimeDir(String)
    case notASocket(String)
    case alreadyRunning(String)
    case probeFailed(String, Int32)
    case syscallFailed(String, Int32)

    var errorDescription: String? {
        switch self {
        case .pathTooLong(let path, let maxLen):
            return "Unix socket path exceeds \(maxLen) bytes: \(path)"
        case .unsafeRuntimeDir(let reason):
            return "Unsafe runtime directory: \(reason)"
        case .notASocket(let path):
            return "Refusing to unlink non-socket path: \(path)"
        case .alreadyRunning(let path):
            return "Another cantrip instance is already active on \(path)"
        case .probeFailed(let path, let code):
            return "Refusing to unlink \(path) (connect probe failed with errno \(code): \(String(cString: strerror(code))))"
        case .syscallFailed(let op, let code):
            return "\(op) failed (errno \(code): \(String(cString: strerror(code))))"
        }
    }
}

enum UnixSocket {
    /// Ensures runtimeDir exists as a real (non-symlink) directory owned by the current uid
    /// with no group/other permissions (0700). Never chmods a pre-existing path; fails closed.
    static func validateRuntimeDir(_ dir: String) throws {
        guard !dir.isEmpty else {
            throw UnixSocketError.unsafeRuntimeDir("path is empty")
        }
        var st = stat()
        if lstat(dir, &st) != 0 {
            if errno != ENOENT {
                throw UnixSocketError.syscallFailed("lstat(\(dir))", errno)
            }
            let parent = (dir as NSString).deletingLastPathComponent
            if !parent.isEmpty && parent != dir {
                var pst = stat()
                if lstat(parent, &pst) != 0 && errno == ENOENT {
                    try FileManager.default.createDirectory(
                        atPath: parent,
                        withIntermediateDirectories: true,
                        attributes: [.posixPermissions: 0o700]
                    )
                }
            }
            let oldMask = umask(0o077)
            let mkRC = mkdir(dir, 0o700)
            let mkErr = errno
            umask(oldMask)
            if mkRC != 0 && mkErr != EEXIST {
                throw UnixSocketError.syscallFailed("mkdir(\(dir))", mkErr)
            }
            if lstat(dir, &st) != 0 {
                throw UnixSocketError.syscallFailed("lstat(\(dir))", errno)
            }
        }
        let fileType = st.st_mode & S_IFMT
        if fileType == S_IFLNK {
            throw UnixSocketError.unsafeRuntimeDir("\(dir) must not be a symlink")
        }
        if fileType != S_IFDIR {
            throw UnixSocketError.unsafeRuntimeDir("\(dir) is not a directory")
        }
        if st.st_uid != getuid() {
            throw UnixSocketError.unsafeRuntimeDir("\(dir) owned by uid \(st.st_uid), expected \(getuid())")
        }
        if (st.st_mode & 0o077) != 0 {
            throw UnixSocketError.unsafeRuntimeDir("\(dir) has group/other permissions (expected 0700)")
        }
    }

    /// Takes an exclusive non-blocking flock inside runtimeDir so a second app launch cannot
    /// displace a live Cantrip.app instance.
    static func acquireInstanceLock(runtimeDir: String) throws -> Int32 {
        try validateRuntimeDir(runtimeDir)
        let lockPath = (runtimeDir as NSString).appendingPathComponent("cantrip-app.lock")
        let oldMask = umask(0o077)
        let fd = open(lockPath, O_CREAT | O_RDWR | O_CLOEXEC, 0o600)
        let openErr = errno
        umask(oldMask)
        guard fd >= 0 else {
            throw UnixSocketError.syscallFailed("open(\(lockPath))", openErr)
        }
        if flock(fd, LOCK_EX | LOCK_NB) != 0 {
            let err = errno
            close(fd)
            if err == EWOULDBLOCK {
                throw UnixSocketError.alreadyRunning(lockPath)
            }
            throw UnixSocketError.syscallFailed("flock(\(lockPath))", err)
        }
        return fd
    }

    static func makeAddress(_ path: String) throws -> sockaddr_un {
        var addr = sockaddr_un()
        addr.sun_family = sa_family_t(AF_UNIX)
        let bytes = Array(path.utf8)
        let maxLen = MemoryLayout.size(ofValue: addr.sun_path) - 1
        guard bytes.count <= maxLen else {
            throw UnixSocketError.pathTooLong(path, maxLen)
        }
        withUnsafeMutablePointer(to: &addr.sun_path) { ptr in
            ptr.withMemoryRebound(to: UInt8.self, capacity: maxLen + 1) { buf in
                for i in 0..<bytes.count {
                    buf[i] = bytes[i]
                }
                buf[bytes.count] = 0
            }
        }
        return addr
    }

    /// Binds and listens on a Unix domain socket safely:
    /// - Validates parent directory ownership/permissions (0700).
    /// - Rejects overlong paths before unlink/bind.
    /// - Only unlinks an existing entry if lstat confirms S_IFSOCK AND connect fails with ECONNREFUSED.
    /// - Applies restrictive umask and chmod(0600) BEFORE listen().
    static func bindListener(path: String, backlog: Int32 = 8) throws -> Int32 {
        try validateRuntimeDir((path as NSString).deletingLastPathComponent)
        var addr = try makeAddress(path)

        var st = stat()
        if lstat(path, &st) == 0 {
            guard (st.st_mode & S_IFMT) == S_IFSOCK else {
                throw UnixSocketError.notASocket(path)
            }
            let probe = socket(AF_UNIX, SOCK_STREAM, 0)
            guard probe >= 0 else {
                throw UnixSocketError.syscallFailed("socket(probe)", errno)
            }
            disableSigPipe(fd: probe)
            let connected = withUnsafePointer(to: &addr) {
                $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                    connect(probe, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
                }
            }
            let probeErr = errno
            close(probe)
            if connected == 0 {
                throw UnixSocketError.alreadyRunning(path)
            }
            guard probeErr == ECONNREFUSED else {
                throw UnixSocketError.probeFailed(path, probeErr)
            }
            if unlink(path) != 0 && errno != ENOENT {
                throw UnixSocketError.syscallFailed("unlink(\(path))", errno)
            }
        } else if errno != ENOENT {
            throw UnixSocketError.syscallFailed("lstat(\(path))", errno)
        }

        let fd = socket(AF_UNIX, SOCK_STREAM, 0)
        guard fd >= 0 else {
            throw UnixSocketError.syscallFailed("socket(AF_UNIX)", errno)
        }
        disableSigPipe(fd: fd)

        let oldMask = umask(0o077)
        let bindRC = withUnsafePointer(to: &addr) {
            $0.withMemoryRebound(to: sockaddr.self, capacity: 1) {
                bind(fd, $0, socklen_t(MemoryLayout<sockaddr_un>.size))
            }
        }
        let bindErr = errno
        umask(oldMask)
        if bindRC != 0 {
            close(fd)
            throw UnixSocketError.syscallFailed("bind(\(path))", bindErr)
        }

        if chmod(path, 0o600) != 0 {
            let err = errno
            close(fd)
            unlink(path)
            throw UnixSocketError.syscallFailed("chmod(\(path))", err)
        }

        if listen(fd, backlog) != 0 {
            let err = errno
            close(fd)
            unlink(path)
            throw UnixSocketError.syscallFailed("listen(\(path))", err)
        }
        return fd
    }

    static func peerPID(fd: Int32) -> pid_t? {
        var pid: pid_t = 0
        var size = socklen_t(MemoryLayout<pid_t>.size)
        guard getsockopt(fd, SOL_LOCAL, LOCAL_PEERPID, &pid, &size) == 0, pid > 0 else { return nil }
        return pid
    }

    static func disableSigPipe(fd: Int32) {
        var one: Int32 = 1
        _ = setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, socklen_t(MemoryLayout<Int32>.size))
    }

    /// Reads bytes up to (not including) `\n` under a single absolute deadline and byte cap.
    /// Returns nil on deadline expiry, premature EOF, or if the line exceeds maxBytes.
    static func readLine(fd: Int32, maxBytes: Int = 65_536, timeoutSeconds: TimeInterval = 2.0) -> Data? {
        let deadline = Date().addingTimeInterval(timeoutSeconds)
        var line = Data()
        var byte: UInt8 = 0

        while line.count < maxBytes {
            guard waitFor(fd: fd, events: Int16(POLLIN), deadline: deadline) else { return nil }
            let n = read(fd, &byte, 1)
            if n == 1 {
                if byte == 0x0A {
                    return line
                }
                line.append(byte)
            } else if n < 0 && errno == EINTR {
                continue
            } else {
                return nil
            }
        }
        return nil
    }

    /// Reads only the declared bytes; EOF or deadline expiry discards partial audio.
    static func readExactly(fd: Int32, count: Int, deadline: Date) -> Data? {
        var data = Data(count: count)
        let complete = data.withUnsafeMutableBytes { (buffer: UnsafeMutableRawBufferPointer) -> Bool in
            guard let base = buffer.baseAddress else { return false }
            var offset = 0
            while offset < count {
                guard waitFor(fd: fd, events: Int16(POLLIN), deadline: deadline) else { return false }
                let n = read(fd, base.advanced(by: offset), count - offset)
                if n > 0 {
                    offset += n
                } else if n == 0 || (errno != EINTR && errno != EAGAIN && errno != EWOULDBLOCK) {
                    return false
                }
            }
            return true
        }
        return complete ? data : nil
    }

    private static func waitFor(fd: Int32, events: Int16, deadline: Date) -> Bool {
        while true {
            let remaining = deadline.timeIntervalSinceNow
            guard remaining > 0 else { return false }
            let waitMs = Int32(min(max(1, ceil(remaining * 1000)), Double(Int32.max)))
            var pfd = pollfd(fd: fd, events: events, revents: 0)
            let result = poll(&pfd, 1, waitMs)
            if result < 0 && errno == EINTR { continue }
            if result == 0 && deadline.timeIntervalSinceNow > 0 { continue }
            return result > 0 && deadline.timeIntervalSinceNow > 0
        }
    }

    /// Writes the entire buffer; deadlines require a non-blocking fd.
    /// Returns false on EPIPE or any I/O error without raising SIGPIPE.
    @discardableResult
    static func writeAll(fd: Int32, data: Data, deadline: Date? = nil) -> Bool {
        if data.isEmpty { return true }
        return data.withUnsafeBytes { rawBuf -> Bool in
            guard let base = rawBuf.baseAddress else { return true }
            var offset = 0
            while offset < rawBuf.count {
                if let deadline, !waitFor(fd: fd, events: Int16(POLLOUT), deadline: deadline) { return false }
                let n = write(fd, base.advanced(by: offset), rawBuf.count - offset)
                if n > 0 {
                    offset += n
                } else if n < 0 && (errno == EINTR || (deadline != nil && (errno == EAGAIN || errno == EWOULDBLOCK))) {
                    continue
                } else {
                    return false
                }
            }
            return true
        }
    }

    /// Owns the listening descriptor and unlinks its socket when the loop exits.
    static func acceptLoop(listenFD: Int32, path: String, isRunning: () -> Bool, onClient: (Int32) -> Void) {
        defer {
            close(listenFD)
            if !path.isEmpty { unlink(path) }
        }
        var pfd = pollfd(fd: listenFD, events: Int16(POLLIN), revents: 0)
        while isRunning() {
            let ready = poll(&pfd, 1, 100)
            if ready < 0 {
                if errno == EINTR { continue }
                usleep(25_000)
                continue
            }
            if ready == 0 { continue }

            let client = accept(listenFD, nil, nil)
            if client < 0 {
                let err = errno
                if !isRunning() { break }
                if isTransientAcceptError(err) {
                    if err != EINTR { usleep(25_000) }
                    continue
                }
                if err == EBADF || err == EINVAL { break }
                usleep(50_000)
                continue
            }
            disableSigPipe(fd: client)
            onClient(client)
        }
    }

    /// Returns true if an accept(2) error is transient and the listener loop should continue.
    static func isTransientAcceptError(_ code: Int32) -> Bool {
        switch code {
        case EINTR, EAGAIN, EWOULDBLOCK, ECONNABORTED, EMFILE, ENFILE, ENOBUFS, ENOMEM:
            return true
        default:
            return false
        }
    }
}
