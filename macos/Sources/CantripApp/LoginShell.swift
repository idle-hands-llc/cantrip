import Foundation

/// An app started from Finder or at login gets none of the variables a shell profile exports,
/// so an API key named by `api_key_env` would be empty. This reads them the way a terminal would.
enum LoginShell {
    private static let marker = "__CANTRIP_ENV__"

    /// The environment of the user's interactive login shell, or empty if it can't be read in time.
    static func environment(timeout: TimeInterval = 5) -> [String: String] {
        let proc = Process()
        proc.executableURL = URL(fileURLWithPath: ProcessInfo.processInfo.environment["SHELL"] ?? "/bin/zsh")
        proc.arguments = ["-lic", "printf '%s' '\(marker)'; /usr/bin/env -0"]
        proc.standardInput = FileHandle.nullDevice
        proc.standardError = FileHandle.nullDevice
        let out = Pipe()
        proc.standardOutput = out
        do {
            try proc.run()
        } catch {
            return [:]
        }
        // Poll instead of reading to end of file, so the deadline holds whatever a profile does:
        // a child can keep the pipe open after the shell is gone, the shell can close its output
        // and stall, write without stopping, or ignore a request to stop.
        let fd = out.fileHandleForReading.fileDescriptor
        guard fcntl(fd, F_SETFL, fcntl(fd, F_GETFL) | O_NONBLOCK) != -1 else {
            kill(proc.processIdentifier, SIGKILL)
            return [:]
        }
        var data = Data()
        var chunk = [UInt8](repeating: 0, count: 65_536)
        var pipeOpen = true
        let deadline = DispatchTime.now() + timeout
        while true {
            let exited = !proc.isRunning // sampled first, so output written just before exit is read
            let n = pipeOpen ? read(fd, &chunk, chunk.count) : 0
            if n > 0 { data.append(contentsOf: chunk[0..<n]) } else if n == 0 { pipeOpen = false }
            if exited && n <= 0 { break }
            if DispatchTime.now() >= deadline || data.count > 1 << 20 {
                if proc.isRunning { kill(proc.processIdentifier, SIGKILL) }
                return [:]
            }
            if n <= 0 { usleep(10_000) }
        }

        // A profile may print before the marker; only what follows it is the environment.
        guard proc.terminationStatus == 0,
              let range = data.range(of: Data(marker.utf8), options: .backwards) else {
            return [:]
        }
        var env: [String: String] = [:]
        for entry in data[range.upperBound...].split(separator: 0) {
            let pair = String(decoding: entry, as: UTF8.self)
            guard let eq = pair.firstIndex(of: "="), eq != pair.startIndex else { continue }
            env[String(pair[..<eq])] = String(pair[pair.index(after: eq)...])
        }
        return env
    }
}
