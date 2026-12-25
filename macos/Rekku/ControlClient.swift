import Darwin
import Foundation

struct ServerStatus: Decodable, Equatable, Sendable {
  let version: String
  let pid: Int
  let started: Date
  let host: String
  let owner: String
  let devices: Int
  var chasm: String?
  var chasmMessage: String?
  /// `running`, or `starting` while the server waits for Tailscale. An older server sends none.
  var state: String?
  var signInURL: URL?

  var isStarting: Bool { state == "starting" }
}

struct PairCode: Decodable, Equatable, Sendable {
  let code: String
  let expires: Date
  let url: String
}

struct PairedDevice: Decodable, Equatable, Identifiable, Sendable {
  let id: String
  let name: String
  let pairedAt: Date
  let lastSeen: Date?
}

struct AwakeStatus: Decodable, Equatable, Sendable {
  let active: Bool
  let activeAgents: Int
  let manualUntil: Date?
}

enum ControlError: Error, Equatable, LocalizedError, Sendable {
  case notRunning
  case timedOut
  case server(String)
  case invalidResponse
  case io(String)

  var errorDescription: String? {
    switch self {
    case .notRunning:
      "The rekku server is not running."
    case .timedOut:
      "The rekku server did not respond in time."
    case .server(let message):
      message
    case .invalidResponse:
      "Received an invalid response from the rekku server."
    case .io(let message):
      message
    }
  }
}

protocol ControlClientProtocol: Sendable {
  func status() async throws -> ServerStatus
  func pair() async throws -> PairCode
  func devices() async throws -> [PairedDevice]
  func removeDevice(id: String) async throws
  func awakeStatus() async throws -> AwakeStatus
  func setAwake(seconds: Int) async throws -> AwakeStatus
  func awakeOff() async throws -> AwakeStatus
}

struct UnixControlClient: ControlClientProtocol {
  let socketPath: String

  init(socketPath: String = UnixControlClient.defaultSocketPath()) {
    self.socketPath = socketPath
  }

  static func defaultStateDirectory() -> URL {
    if let stateDir = ProcessInfo.processInfo.environment["REKKU_STATE_DIR"], !stateDir.isEmpty {
      return URL(fileURLWithPath: stateDir, isDirectory: true)
    }
    return FileManager.default.homeDirectoryForCurrentUser
      .appendingPathComponent("Library/Application Support/Rekku", isDirectory: true)
  }

  static func defaultSocketPath() -> String {
    defaultStateDirectory()
      .appendingPathComponent("rekku.sock")
      .path
  }

  func status() async throws -> ServerStatus {
    try await call(ControlRequest(cmd: "status"))
  }

  func pair() async throws -> PairCode {
    try await call(ControlRequest(cmd: "pair"))
  }

  func devices() async throws -> [PairedDevice] {
    let response: DeviceListResponse = try await call(ControlRequest(cmd: "devices"))
    return response.devices
  }

  func removeDevice(id: String) async throws {
    let _: EmptyResponse = try await call(ControlRequest(cmd: "removeDevice", id: id))
  }

  func awakeStatus() async throws -> AwakeStatus {
    try await call(ControlRequest(cmd: "awakeStatus"))
  }

  func setAwake(seconds: Int) async throws -> AwakeStatus {
    try await call(ControlRequest(cmd: "awake", seconds: seconds))
  }

  func awakeOff() async throws -> AwakeStatus {
    try await call(ControlRequest(cmd: "awakeOff"))
  }

  private func call<Response: Decodable & Sendable>(_ request: ControlRequest) async throws
    -> Response
  {
    let path = socketPath
    let payload = try JSONEncoder().encode(request)
    let rawReply = try await Task.detached(priority: .userInitiated) {
      try Self.exchangeLine(socketPath: path, requestPayload: payload)
    }.value

    let decoder = Self.makeDecoder()
    let header: ReplyHeader
    do {
      header = try decoder.decode(ReplyHeader.self, from: rawReply)
    } catch {
      throw ControlError.invalidResponse
    }

    guard header.ok else {
      throw ControlError.server(header.error ?? "The rekku server returned an error.")
    }

    do {
      return try decoder.decode(Response.self, from: rawReply)
    } catch {
      throw ControlError.invalidResponse
    }
  }

  private static func makeDecoder() -> JSONDecoder {
    let decoder = JSONDecoder()
    decoder.dateDecodingStrategy = .custom { decoder in
      let container = try decoder.singleValueContainer()
      let text = try container.decode(String.self)
      if let date = try? Date(text, strategy: .iso8601) {
        return date
      }
      let fractional = Date.ISO8601FormatStyle(includingFractionalSeconds: true)
      if let date = try? Date(text, strategy: fractional) {
        return date
      }
      throw DecodingError.dataCorruptedError(
        in: container,
        debugDescription: "Invalid ISO 8601 date: \(text)"
      )
    }
    return decoder
  }

  private static func exchangeLine(socketPath: String, requestPayload: Data) throws -> Data {
    let fd = Darwin.socket(AF_UNIX, SOCK_STREAM, 0)
    guard fd >= 0 else {
      let code = errno
      throw ControlError.io(Self.posixMessage("Could not create socket", code: code))
    }
    defer { _ = Darwin.close(fd) }

    var noSigPipe: Int32 = 1
    _ = setsockopt(
      fd,
      SOL_SOCKET,
      SO_NOSIGPIPE,
      &noSigPipe,
      socklen_t(MemoryLayout<Int32>.size)
    )

    var timeout = timeval(tv_sec: 3, tv_usec: 0)
    _ = setsockopt(
      fd,
      SOL_SOCKET,
      SO_RCVTIMEO,
      &timeout,
      socklen_t(MemoryLayout<timeval>.size)
    )
    _ = setsockopt(
      fd,
      SOL_SOCKET,
      SO_SNDTIMEO,
      &timeout,
      socklen_t(MemoryLayout<timeval>.size)
    )

    var address = sockaddr_un()
    address.sun_family = sa_family_t(AF_UNIX)
    address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)

    let pathBytes = Array(socketPath.utf8)
    let maxPathLength = MemoryLayout.size(ofValue: address.sun_path)
    guard pathBytes.count < maxPathLength else {
      throw ControlError.io("Socket path is too long.")
    }

    withUnsafeMutableBytes(of: &address.sun_path) { rawBuffer in
      for (index, byte) in pathBytes.enumerated() {
        rawBuffer[index] = byte
      }
      rawBuffer[pathBytes.count] = 0
    }

    while true {
      let connectResult = withUnsafePointer(to: &address) { pointer in
        pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { sockAddr in
          Darwin.connect(fd, sockAddr, socklen_t(MemoryLayout<sockaddr_un>.size))
        }
      }
      if connectResult == 0 {
        break
      }
      let code = errno
      if code == EINTR {
        continue
      }
      if code == ENOENT || code == ECONNREFUSED {
        throw ControlError.notRunning
      }
      throw ControlError.io(Self.posixMessage("Could not connect to server", code: code))
    }

    var outbound = requestPayload
    outbound.append(0x0A)
    try outbound.withUnsafeBytes { rawBuffer in
      guard let base = rawBuffer.baseAddress else { return }
      var totalWritten = 0
      while totalWritten < outbound.count {
        let written = Darwin.send(
          fd,
          base.advanced(by: totalWritten),
          outbound.count - totalWritten,
          0
        )
        if written < 0 {
          let code = errno
          if code == EINTR { continue }
          throw ControlError.io(Self.posixMessage("Failed writing to server", code: code))
        }
        if written == 0 {
          throw ControlError.io("Connection closed while sending request.")
        }
        totalWritten += written
      }
    }

    let maxReplyBytes = 1 << 20
    var received = Data()
    var buffer = [UInt8](repeating: 0, count: 4096)

    while received.count < maxReplyBytes {
      let count = Darwin.recv(fd, &buffer, buffer.count, 0)
      if count < 0 {
        let code = errno
        if code == EINTR { continue }
        if code == EAGAIN || code == EWOULDBLOCK {
          throw ControlError.timedOut
        }
        throw ControlError.io(Self.posixMessage("Failed reading from server", code: code))
      }
      if count == 0 {
        break
      }
      if let newlineIndex = buffer[0..<count].firstIndex(of: 0x0A) {
        received.append(contentsOf: buffer[0..<newlineIndex])
        break
      }
      received.append(contentsOf: buffer[0..<count])
    }

    guard !received.isEmpty else {
      throw ControlError.invalidResponse
    }
    return received
  }

  private static func posixMessage(_ prefix: String, code: Int32) -> String {
    var buffer = [CChar](repeating: 0, count: 256)
    let result = strerror_r(code, &buffer, buffer.count)
    let reason: String
    if result == 0 {
      let bytes = buffer.prefix { $0 != 0 }.map { UInt8(bitPattern: $0) }
      reason = String(decoding: bytes, as: UTF8.self)
    } else {
      reason = "POSIX error \(code)"
    }
    return "\(prefix): \(reason)."
  }
}

private struct ControlRequest: Encodable {
  let cmd: String
  var id: String?
  var seconds: Int?
}

private struct ReplyHeader: Decodable {
  let ok: Bool
  let error: String?
}

private struct DeviceListResponse: Decodable, Sendable {
  let devices: [PairedDevice]
}

private struct EmptyResponse: Decodable, Sendable {}

#if DEBUG
  actor MockControlClient: ControlClientProtocol {
    var serverStatus: ServerStatus?
    var awake: AwakeStatus
    var pairedDevices: [PairedDevice]
    var nextPairCode: PairCode

    init(
      serverStatus: ServerStatus? = ServerStatus(
        version: "0.1.0",
        pid: 48210,
        started: Date().addingTimeInterval(-3600 * 3),
        host: "rekku.tail1234.ts.net",
        owner: "christian@example.com",
        devices: 2
      ),
      awake: AwakeStatus = AwakeStatus(
        active: true,
        activeAgents: 2,
        manualUntil: Date().addingTimeInterval(3600)
      ),
      pairedDevices: [PairedDevice] = [
        PairedDevice(
          id: "dev_iphone16",
          name: "Christian's iPhone",
          pairedAt: Date().addingTimeInterval(-86400 * 5),
          lastSeen: Date().addingTimeInterval(-180)
        ),
        PairedDevice(
          id: "dev_ipadpro",
          name: "iPad Pro",
          pairedAt: Date().addingTimeInterval(-86400 * 12),
          lastSeen: nil
        ),
      ],
      nextPairCode: PairCode = PairCode(
        code: "K7M2P9QX",
        expires: Date().addingTimeInterval(280),
        url: "rekku://pair?host=rekku.tail1234.ts.net&code=K7M2P9QX"
      )
    ) {
      self.serverStatus = serverStatus
      self.awake = awake
      self.pairedDevices = pairedDevices
      self.nextPairCode = nextPairCode
    }

    func status() async throws -> ServerStatus {
      guard let serverStatus else { throw ControlError.notRunning }
      return serverStatus
    }

    func pair() async throws -> PairCode {
      guard serverStatus != nil else { throw ControlError.notRunning }
      return nextPairCode
    }

    func devices() async throws -> [PairedDevice] {
      guard serverStatus != nil else { throw ControlError.notRunning }
      return pairedDevices
    }

    func removeDevice(id: String) async throws {
      guard serverStatus != nil else { throw ControlError.notRunning }
      pairedDevices.removeAll { $0.id == id }
    }

    func awakeStatus() async throws -> AwakeStatus {
      guard serverStatus != nil else { throw ControlError.notRunning }
      return awake
    }

    func setAwake(seconds: Int) async throws -> AwakeStatus {
      guard serverStatus != nil else { throw ControlError.notRunning }
      awake = AwakeStatus(
        active: true,
        activeAgents: awake.activeAgents,
        manualUntil: Date().addingTimeInterval(TimeInterval(seconds))
      )
      return awake
    }

    func awakeOff() async throws -> AwakeStatus {
      guard serverStatus != nil else { throw ControlError.notRunning }
      awake = AwakeStatus(
        active: false,
        activeAgents: awake.activeAgents,
        manualUntil: nil
      )
      return awake
    }
  }
#endif
