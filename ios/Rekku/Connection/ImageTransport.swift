import Foundation
import RekkuProtocol

/// The image requests of the server. The app uses `HTTPImageTransport`. The `-demo` launch argument
/// uses an invented Mac instead.
protocol ImageTransport: Sendable {
  /// Safe to repeat: the same file gives the same answer.
  func upload(_ file: Data, type: ImageType) async throws -> ChatImage
  func download(_ image: ImageID) async throws -> Data
}

enum ImageRequestFailure: LocalizedError {
  /// The server refused the request, for the reason in the message.
  case refused(ImageError)
  case unexpectedStatus(Int)

  var errorDescription: String? {
    switch self {
    case .refused(let error): error.message
    case .unexpectedStatus(let status): "The server answered with HTTP status \(status)."
    }
  }
}

/// `POST /v1/images` and `GET /v1/images/<image>`, with the device token.
struct HTTPImageTransport: ImageTransport {
  let host: String
  let token: String
  let session: URLSession

  func upload(_ file: Data, type: ImageType) async throws -> ChatImage {
    var request = try makeRequest(path: "/v1/images")
    request.httpMethod = "POST"
    request.setValue(type.rawValue, forHTTPHeaderField: "Content-Type")
    let answer = try Self.body(of: try await session.upload(for: request, from: file))
    return try JSONDecoder().decode(ChatImage.self, from: answer)
  }

  func download(_ image: ImageID) async throws -> Data {
    let request = try makeRequest(path: "/v1/images/\(image.rawValue)")
    return try Self.body(of: try await session.data(for: request))
  }

  private func makeRequest(path: String) throws -> URLRequest {
    guard let url = URL(string: "https://\(host)\(path)") else { throw URLError(.badURL) }
    // The session waits much longer, for the WebSocket.
    var request = URLRequest(url: url, timeoutInterval: 30)
    request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    return request
  }

  private static func body(of answer: (Data, URLResponse)) throws -> Data {
    let (data, response) = answer
    let status = (response as? HTTPURLResponse)?.statusCode ?? 0
    if status == 200 { return data }
    if let error = try? JSONDecoder().decode(ImageError.self, from: data) {
      throw ImageRequestFailure.refused(error)
    }
    throw ImageRequestFailure.unexpectedStatus(status)
  }
}
