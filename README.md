# Catflap

A barebones Kubernetes Gateway API implementation, built for a presentation about learning Gateway API by building one.

## Running

Requires: `kind`, `kubectl`, `docker`, `just`, `go`

```bash
just setup-cluster
just run
```

## Demo

```bash
just demo-port-forward  # Terminal 1
just demo-logs           # Terminal 2
just demo-curl           # Terminal 3
just demo-curl-unknown
```

## Presenting

Requires: `presenterm`

```bash
presenterm presentation.md
```
