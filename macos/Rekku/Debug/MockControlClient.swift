#if DEBUG
  import Foundation

  actor MockControlClient: ControlClientProtocol {
    private let serverStatus: ServerStatus?
    private var awake = AwakeStatus.sample
    private var pairedDevices = PairedDevice.samples

    init(serverStatus: ServerStatus? = .sample) {
      self.serverStatus = serverStatus
    }

    func status() async throws -> ServerStatus {
      guard let serverStatus else { throw ControlError.notRunning }
      return serverStatus
    }

    func pair() async throws -> PairCode {
      guard serverStatus != nil else { throw ControlError.notRunning }
      return .sample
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
        active: true, manualUntil: Date().addingTimeInterval(TimeInterval(seconds)))
      return awake
    }

    func awakeOff() async throws -> AwakeStatus {
      guard serverStatus != nil else { throw ControlError.notRunning }
      awake = AwakeStatus(active: false, manualUntil: nil)
      return awake
    }
  }

  extension ServerStatus {
    static let sample = ServerStatus(
      version: "0.1.0",
      pid: 48210,
      host: "rekku.tail1234.ts.net",
      owner: "christian@example.com"
    )

    static let signInSample = ServerStatus(
      version: "0.1.0",
      pid: 48210,
      host: "",
      owner: "",
      state: "starting",
      signInURL: URL(string: "https://login.tailscale.com/a/example")
    )
  }

  extension AwakeStatus {
    static var sample: AwakeStatus {
      AwakeStatus(active: true, manualUntil: Date().addingTimeInterval(3600))
    }
  }

  extension PairedDevice {
    static var samples: [PairedDevice] {
      [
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
      ]
    }
  }

  extension PairCode {
    static var sample: PairCode {
      PairCode(
        code: "K7M2P9QX",
        expires: Date().addingTimeInterval(280),
        url: "rekku://pair?host=rekku.tail1234.ts.net&code=K7M2P9QX"
      )
    }
  }
#endif
