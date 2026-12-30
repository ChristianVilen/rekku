import Foundation

/// The body of `POST /v1/pair`.
public struct PairRequest: Codable, Equatable, Sendable {
  public var code: String
  public var deviceName: String

  public init(code: String, deviceName: String) {
    self.code = code
    self.deviceName = deviceName
  }
}

/// The `200` answer of `POST /v1/pair`.
public struct PairResponse: Codable, Equatable, Sendable {
  public var deviceId: String
  /// The device token. The phone gets it one time.
  public var token: String

  public init(deviceId: String, token: String) {
    self.deviceId = deviceId
    self.token = token
  }
}

/// The error body returned by `POST /v1/pair`, `POST /v1/images`, `GET /v1/images/<image>`, and
/// `POST /v1/action`. It has the fields `code` and `message` of `ServerError`.
public struct HTTPError: Codable, Equatable, Sendable {
  public var code: ErrorCode
  public var message: String

  public init(code: ErrorCode, message: String) {
    self.code = code
    self.message = message
  }
}

public typealias PairError = HTTPError

public typealias ImageError = HTTPError

public typealias ActionError = HTTPError

/// One image that the Mac has. It is the `200` answer of `POST /v1/images`, and it is in the
/// `images` of a prompt or tool item.
public struct ChatImage: Codable, Hashable, Identifiable, Sendable {
  /// The SHA-256 of the uploaded file for prompt images, or a deterministic hash of the tool image
  /// reference for tool items.
  public var image: ImageID
  public var type: ImageType?
  /// In pixels.
  public var width: Int
  /// In pixels.
  public var height: Int
  /// The size of the file.
  public var bytes: Int?

  public var id: ImageID { image }

  public init(
    image: ImageID, type: ImageType? = nil, width: Int, height: Int, bytes: Int? = nil
  ) {
    self.image = image
    self.type = type
    self.width = width
    self.height = height
    self.bytes = bytes
  }
}
