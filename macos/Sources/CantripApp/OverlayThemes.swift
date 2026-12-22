import Darwin
import Foundation
import Metal

struct OverlayMessage: Decodable {
    let state: String
    let level: Double?
    let monitor: String?
    let rect: [Double]?
    let radius: Double?
    let style: String?
    let instant: Bool?
    let bands: [Double]?
    let wave: [Double]?
    let shader: String?
    let shader_cache: String?
    let session: UInt64?
    let preview: String?
}

struct OverlayThemeRequest: Equatable {
    let style: String
    let leaf: String
    let cacheIdentity: String?
    let session: UInt64?
    let preview: String?

    var isDevelopmentPreview: Bool { preview == "dev" }
}

struct ThemeCache: Decodable {
    let path: String
    let identity: String

    private enum CodingKeys: String, CodingKey {
        case path = "themes_cache_dir"
        case identity = "themes_cache_id"
    }

    private static let artifactPattern = try! NSRegularExpression(pattern: #"\A([a-z0-9][a-z0-9-]{0,31})\.[a-f0-9]{64}\.msl\z"#)

    func read(_ request: OverlayThemeRequest) throws -> String {
        guard let match = Self.artifactPattern.firstMatch(in: request.leaf, range: NSRange(request.leaf.startIndex..., in: request.leaf)),
              let slug = Range(match.range(at: 1), in: request.leaf), request.style == "custom/" + request.leaf[slug] else {
            throw ThemeLoadError("invalid Metal artifact filename for the requested style")
        }
        guard request.cacheIdentity == identity else {
            throw ThemeLoadError("theme cache differs from the daemon's; check its XDG_CACHE_HOME and restart Cantrip")
        }
        return try Self.readValidatedArtifact(path: path, leaf: request.leaf)
    }

    static func readArtifact(path: String, leaf: String) throws -> String {
        guard Self.artifactPattern.firstMatch(in: leaf, range: NSRange(leaf.startIndex..., in: leaf)) != nil else {
            throw ThemeLoadError("invalid Metal artifact filename")
        }
        return try readValidatedArtifact(path: path, leaf: leaf)
    }

    private static func readValidatedArtifact(path: String, leaf: String) throws -> String {
        let root = try openRoot(path: path)
        defer { close(root) }
        let fd = openat(root, leaf, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        guard fd >= 0 else { throw ThemeLoadError("cannot open artifact (missing, inaccessible or a symlink)") }
        let file = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        defer { try? file.close() }
        var info = stat()
        let limit = 4 << 20 // Same bound as the Go theme store.
        guard fstat(fd, &info) == 0, info.st_mode & S_IFMT == S_IFREG,
              info.st_uid == geteuid(), info.st_mode & 0o777 == 0o600,
              info.st_size > 0, info.st_size <= limit else {
            throw ThemeLoadError("artifact must be a nonempty private 0600 file of at most 4 MiB")
        }
        guard let data = try file.read(upToCount: limit + 1), !data.isEmpty, data.count <= limit,
              let source = String(data: data, encoding: .utf8) else {
            throw ThemeLoadError("artifact is not bounded UTF-8 Metal source")
        }
        return source
    }

    private static func openRoot(path: String) throws -> Int32 {
        // Match the Go store's two Darwin system aliases, without resolving user symlinks.
        let alias = ["/tmp", "/var"].contains { path == $0 || path.hasPrefix($0 + "/") }
        let canonical = alias ? "/private" + path : path
        let parts = canonical.dropFirst().split(separator: "/", omittingEmptySubsequences: false)
        guard canonical.hasPrefix("/"), !canonical.contains("\0"), !parts.isEmpty,
              parts.allSatisfy({ !$0.isEmpty && $0 != "." && $0 != ".." }) else {
            throw ThemeLoadError("invalid local theme cache directory")
        }
        let flags = O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC
        var fd = open("/", flags)
        guard fd >= 0 else { throw ThemeLoadError("cannot open filesystem root") }
        for component in parts {
            let next = openat(fd, String(component), flags)
            close(fd)
            guard next >= 0 else { throw ThemeLoadError("local theme cache is missing, inaccessible or a symlink") }
            fd = next
        }
        var info = stat()
        guard fstat(fd, &info) == 0, info.st_uid == geteuid(), info.st_mode & 0o777 == 0o700 else {
            close(fd)
            throw ThemeLoadError("local theme cache must be owned by you with mode 0700")
        }
        return fd
    }
}

struct ThemeLoadError: LocalizedError {
    let errorDescription: String?
    init(_ description: String) { errorDescription = description }
}

/// Owns the loaded pipeline, independently of the lifetime of its cache file.
@MainActor
final class OverlayThemes {
    private let load: (OverlayThemeRequest) async throws -> MTLRenderPipelineState
    private let diagnose: (String, String) -> Void
    private(set) var pipeline: MTLRenderPipelineState?
    private var request: OverlayThemeRequest?
    private var revision: UInt64 = 0
    private var loading = false
    private var needsLoad = false
    private var controllingClient: UInt64?
    private var session: UInt64?
    private var sessionEnded = false

    init(load: @escaping (OverlayThemeRequest) async throws -> MTLRenderPipelineState,
         diagnose: @escaping (String, String) -> Void) {
        self.load = load
        self.diagnose = diagnose
    }

    func apply(_ frame: OverlayMessage, client: UInt64) -> Bool {
        if let controllingClient, client < controllingClient { return false }
        if client != controllingClient {
            reset()
            controllingClient = client
        }
        if let generation = frame.session {
            if let session, generation < session || (generation == session && sessionEnded) { return false }
            session = generation
            sessionEnded = frame.state != "listening"
        }
        guard frame.state == "listening", let style = frame.style, style.hasPrefix("custom/"),
              let leaf = frame.shader, !leaf.isEmpty else {
            clear()
            return true
        }
        let next = OverlayThemeRequest(style: style, leaf: leaf, cacheIdentity: frame.shader_cache,
                                       session: frame.session, preview: frame.preview)
        guard request != next else { return true }
        let sameDevelopmentPreview = next.isDevelopmentPreview && request?.isDevelopmentPreview == true
            && request?.session == next.session && request?.style == next.style && request?.cacheIdentity == next.cacheIdentity
        if !sameDevelopmentPreview { pipeline = nil }
        request = next
        revision &+= 1
        needsLoad = true
        loadIfNeeded()
        return true
    }

    func disconnect(client: UInt64) -> Bool {
        guard controllingClient == client else { return false }
        reset()
        return true
    }

    func reset() {
        controllingClient = nil
        session = nil
        sessionEnded = false
        clear()
    }

    private func clear() {
        guard request != nil else { return }
        revision &+= 1
        request = nil
        needsLoad = false
        pipeline = nil
    }

    private func loadIfNeeded() {
        guard !loading, needsLoad, let request else { return }
        let revision = self.revision
        loading = true
        needsLoad = false
        Task {
            do {
                let next = try await load(request)
                if self.revision == revision { pipeline = next }
            } catch {
                if self.revision == revision { diagnose(request.style, error.localizedDescription) }
            }
            loading = false
            loadIfNeeded()
        }
    }
}
