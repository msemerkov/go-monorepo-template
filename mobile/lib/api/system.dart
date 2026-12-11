import 'client.dart';
import 'constants.dart';

class ServiceStatus {
  const ServiceStatus({
    required this.name,
    required this.healthy,
    this.version,
    this.commit,
    this.startedAt,
  });

  factory ServiceStatus.fromJson(Object? json) {
    if (json is! Map<Object?, Object?>) {
      throw const ApiException(200, 'invalid_response');
    }
    final name = json['name'];
    final healthy = json['healthy'];
    if (name is! String || healthy is! bool) {
      throw const ApiException(200, 'invalid_response');
    }
    return ServiceStatus(
      name: name,
      healthy: healthy,
      version: _optionalString(json['version']),
      commit: _optionalString(json['commit']),
      startedAt: _optionalString(json['started_at']),
    );
  }

  final String name;
  final bool healthy;
  final String? version;
  final String? commit;
  final String? startedAt;

  static String? _optionalString(Object? value) {
    if (value == null) {
      return null;
    }
    if (value is! String) {
      throw const ApiException(200, 'invalid_response');
    }
    return value;
  }
}

class SystemStatus {
  const SystemStatus({required this.healthy, required this.services});

  factory SystemStatus.fromJson(Object? json) {
    if (json is! Map<Object?, Object?>) {
      throw const ApiException(200, 'invalid_response');
    }
    final healthy = json['healthy'];
    final rawServices = json['services'];
    if (healthy is! bool || rawServices is! List<Object?>) {
      throw const ApiException(200, 'invalid_response');
    }
    return SystemStatus(
      healthy: healthy,
      services: rawServices.map(ServiceStatus.fromJson).toList(growable: false),
    );
  }

  final bool healthy;
  final List<ServiceStatus> services;
}

Future<SystemStatus> fetchSystemStatus(ApiClient client) async {
  final data = await client.getJson(ApiPaths.systemStatus);
  return SystemStatus.fromJson(data);
}
