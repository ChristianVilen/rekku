import Foundation
import Network
import TailscaleKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "tailnet")

/// Nonisolated LocalAPI HTTP client, proxy configuration, and persistent storage helpers for the
/// embedded Tailscale node.
enum TailscaleLocalAPI {
  private static let busWatchMask: Ipn.NotifyWatchOpt = [.initialState, .noPrivateKeys]
  private static let busWatchTimeout: TimeInterval = 60 * 60 * 24 * 7

  static func close(_ node: TailscaleNode) async {
    await Task.detached { try? await node.close() }.value
  }

  static func isDeadLoopbackError(_ error: (any Error)?, includeTimeout: Bool = false) -> Bool {
    guard let error else { return false }
    if let urlError = error as? URLError {
      if urlError.code == .cannotConnectToHost { return true }
      if includeTimeout && urlError.code == .timedOut { return true }
    }
    let nsError = error as NSError
    return nsError.domain == NSPOSIXErrorDomain
      && nsError.code == Int(POSIXErrorCode.ECONNREFUSED.rawValue)
  }

  static func stateDirectoryURL() throws -> URL {
    guard
      let appSupport = FileManager.default.urls(
        for: .applicationSupportDirectory, in: .userDomainMask
      ).first
    else {
      throw Tailnet.Failure.missingStateDirectory
    }
    return appSupport.appending(path: "Tailscale", directoryHint: .isDirectory)
  }

  static func prepareStateDirectory() throws -> URL {
    var dir = try stateDirectoryURL()
    let path = dir.path(percentEncoded: false)
    let attributes: [FileAttributeKey: Any] = [
      .protectionKey: FileProtectionType.completeUntilFirstUserAuthentication
    ]
    try FileManager.default.createDirectory(
      at: dir, withIntermediateDirectories: true, attributes: attributes)
    try FileManager.default.setAttributes(attributes, ofItemAtPath: path)

    var resourceValues = URLResourceValues()
    resourceValues.isExcludedFromBackup = true
    try dir.setResourceValues(resourceValues)
    return dir
  }

  static func makeProxySession(
    for node: TailscaleNode
  ) async throws -> (URLSession, TailscaleNode.LoopbackConfig) {
    let config = URLSessionConfiguration.ephemeral
    let loopback = try await config.proxyVia(node)
    config.proxyConfigurations = config.proxyConfigurations.map { proxyConfig in
      var updated = proxyConfig
      updated.allowFailover = false
      return updated
    }
    // Raise URLSession's default 60 s request timeout so idle proxied connections stay open
    // (tailscale/tailscale#21220 hits the same default on the IPN bus watch).
    config.timeoutIntervalForRequest = busWatchTimeout
    config.timeoutIntervalForResource = busWatchTimeout
    return (URLSession(configuration: config), loopback)
  }

  static func makeProxy(
    loopback: TailscaleNode.LoopbackConfig, id: Int
  ) -> TailnetProxy? {
    guard let ip = loopback.ip, let port = loopback.port,
      let endpointPort = NWEndpoint.Port(String(port))
    else { return nil }
    var configuration = ProxyConfiguration(
      socksv5Proxy: .hostPort(host: NWEndpoint.Host(ip), port: endpointPort))
    configuration.applyCredential(username: "tsnet", password: loopback.proxyCredential)
    // Without the node, a load must fail and not go around the tailnet.
    configuration.allowFailover = false
    return TailnetProxy(id: id, configuration: configuration)
  }

  static func streamIPNBus(
    loopback: TailscaleNode.LoopbackConfig,
    onNotify: @escaping @Sendable (Ipn.Notify) async -> Void
  ) async -> (receivedNotify: Bool, error: (any Error)?) {
    var receivedNotify = false
    do {
      let request = try localAPIRequest(
        loopback: loopback,
        endpoint: "watch-ipn-bus",
        method: "GET",
        queryItems: [URLQueryItem(name: "mask", value: String(busWatchMask.rawValue))],
        timeout: busWatchTimeout)

      let config = URLSessionConfiguration.ephemeral
      config.timeoutIntervalForRequest = busWatchTimeout
      config.timeoutIntervalForResource = busWatchTimeout
      let session = URLSession(configuration: config)
      defer { session.invalidateAndCancel() }

      let (bytes, response) = try await session.bytes(for: request)
      guard let http = response as? HTTPURLResponse else {
        throw Tailnet.Failure.busStatus(0)
      }
      guard (200..<300).contains(http.statusCode) else {
        throw Tailnet.Failure.busStatus(http.statusCode)
      }

      let decoder = JSONDecoder()
      for try await line in bytes.lines {
        if Task.isCancelled { break }
        guard !line.isEmpty, let data = line.data(using: .utf8) else { continue }
        do {
          let notify = try decoder.decode(Ipn.Notify.self, from: data)
          receivedNotify = true
          await onNotify(notify)
        } catch {
          logger.debug(
            "Could not decode IPN notify: \(error.localizedDescription, privacy: .public)")
        }
      }
      return (receivedNotify, nil)
    } catch {
      return (receivedNotify, error)
    }
  }

  static func probeLocalAPI(
    loopback: TailscaleNode.LoopbackConfig,
    timeout: TimeInterval = 2
  ) async -> (any Error)? {
    do {
      let request = try localAPIRequest(
        loopback: loopback,
        endpoint: "status",
        method: "GET",
        queryItems: [URLQueryItem(name: "peers", value: "false")],
        timeout: timeout)
      let config = URLSessionConfiguration.ephemeral
      config.timeoutIntervalForRequest = timeout
      let session = URLSession(configuration: config)
      defer { session.invalidateAndCancel() }
      _ = try await session.data(for: request)
      return nil
    } catch {
      return error
    }
  }

  static func postLocalAPI(
    endpoint: String,
    timeout: TimeInterval,
    loopback: TailscaleNode.LoopbackConfig
  ) async {
    guard
      let request = try? localAPIRequest(
        loopback: loopback,
        endpoint: endpoint,
        method: "POST",
        timeout: timeout)
    else { return }
    let config = URLSessionConfiguration.ephemeral
    config.timeoutIntervalForRequest = timeout
    let session = URLSession(configuration: config)
    defer { session.invalidateAndCancel() }
    do {
      _ = try await session.data(for: request)
    } catch {
      logger.info(
        "Tailscale local API POST /\(endpoint, privacy: .public) failed: \(error.localizedDescription, privacy: .public)"
      )
    }
  }

  private static func localAPIRequest(
    loopback: TailscaleNode.LoopbackConfig,
    endpoint: String,
    method: String,
    queryItems: [URLQueryItem]? = nil,
    timeout: TimeInterval
  ) throws -> URLRequest {
    guard let ip = loopback.ip, let port = loopback.port else {
      throw Tailnet.Failure.invalidLoopbackAddress
    }
    var components = URLComponents()
    components.scheme = "http"
    components.host = ip
    components.port = port
    components.path = "/localapi/v0/\(endpoint)"
    components.queryItems = queryItems
    guard let url = components.url else {
      throw Tailnet.Failure.invalidLoopbackAddress
    }

    var request = URLRequest(url: url, timeoutInterval: timeout)
    request.httpMethod = method
    let basicAuth = Data("tsnet:\(loopback.localAPIKey)".utf8).base64EncodedString()
    request.setValue("Basic \(basicAuth)", forHTTPHeaderField: "Authorization")
    request.setValue("localapi", forHTTPHeaderField: "Sec-Tailscale")
    return request
  }
}
