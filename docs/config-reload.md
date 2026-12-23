# Config reload and endpoint lock

## Endpoint lock

The configuration file is the only source of the **identity** of receivers and destinations:

- The address: the listen address of a receiver, the endpoint and the protocol of a destination, the load-balancing backends (static list or DNS name), and the Kafka brokers.
- The credentials: TLS, headers (for example `authorization` or an API key), and Kafka SASL.

The UI and the API cannot change the identity. Thus a person with access to the UI cannot send telemetry to a different place.

You can change all other settings in the UI and the API while the proxy runs:

| Item | You can change |
|---|---|
| Receiver | Enable or disable, maximum message size |
| Kafka receiver | Enable or disable, topics, encoding, consumer group, initial offset |
| Destination | Enable or disable, remove, primary, signals, timeout, queue, retries, compression, batching, forwarded headers, load-balancing routing, fault injection |
| Kafka destination | The destination settings, topics, encoding |
| Black hole | All settings. You can also add black holes |

The Composer, resend and the connection test send only to configured destinations (black holes included). Ad-hoc endpoints are not available.

When a change tries to modify the identity, the API answers `403 Forbidden` with the message "endpoints come from the config file".

## Reload the config

To change an address or credentials, edit the configuration file. Then reload it. The proxy applies the receivers, the destinations, the answer mode and the processors from the file. Receivers and destinations that did not change continue without a restart. The command-line flags stay stronger than the file: for example, `--grpc-listen` keeps its address and the `--forward` destinations stay. A save writes them to the file too, and a start with the same `--forward` does not add a destination again.

There are three ways to reload:

1. Send `SIGHUP` to the process:

   ```bash
   kill -HUP $(pidof otel-swissknife)
   ```

   `SIGTERM` and `SIGINT` stop the proxy (graceful shutdown). They do not reload.

2. Open **Settings** from the ⚙ menu and click **Reload from file**.

3. Call the reload endpoint, if you configure it:

   ```yaml
   config_file:
     reload:
       path: /-/reload  # default; must not be under /api/
       method: POST     # default; any HTTP method
       no_auth: false   # default; true makes the endpoint open when ui.auth is set
   ```

   ```bash
   curl -X POST http://localhost:8080/-/reload
   ```

   The endpoint is on the UI port. It is off when `config_file.reload` is not set. When `ui.auth` is set, the endpoint needs the same sign-in as the UI, unless `no_auth` is true.

When the new file is not valid, or when a part of it cannot start (for example, a port is in use), the reload fails. The proxy then puts the previous settings back, thus the running configuration does not change. The file on disk stays as you wrote it: a save does not write over it unless you confirm. The proxy writes the error to its log, and the endpoint answers with the error.

Each reload, also a failed reload, puts a mark on the [rate chart](rate-chart.md) of each signal.

A reload keeps the sections that an [OpAMP server](opamp-client.md#managed-sections) manages.

In a distributed setup, Main can also [reload an ingestor or an analyzer](cluster.md#config-of-an-instance).

In Kubernetes, change the ConfigMap, wait until the kubelet updates the mounted file, and then call the reload endpoint (for example from a sidecar or a CI job).
