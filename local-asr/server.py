"""Minimal OpenAI-compatible local ASR server for cantrip (Linux/CPU/ONNX).

Exposes:
  GET  /health
  POST /v1/audio/transcriptions  (multipart/form-data: file, model, language)

Uses onnx-asr with NVIDIA Parakeet TDT 0.6B v3 (int8) by default so the same
model name configured for Speaches works offline on localhost:8786.
"""

from __future__ import annotations

import argparse
import email.parser
import email.policy
import ipaddress
import json
import os
import socket
import sys
import tempfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

MAX_BODY_BYTES = 64 * 1024 * 1024
REQUEST_TIMEOUT_SEC = 15.0
MAX_CONCURRENT_REQUESTS = 2

MODEL_ALIASES = {
    "istupakov/parakeet-tdt-0.6b-v3-onnx": "nemo-parakeet-tdt-0.6b-v3",
    "parakeet-tdt-0.6b-v3": "nemo-parakeet-tdt-0.6b-v3",
    "istupakov/parakeet-tdt-0.6b-v2-onnx": "nemo-parakeet-tdt-0.6b-v2",
    "parakeet-tdt-0.6b-v2": "nemo-parakeet-tdt-0.6b-v2",
}


def resolve_loopback_bind(host: str) -> tuple[str, int]:
    """Validate and normalize host to a concrete numeric loopback IP and socket family.

    Normalizes 'localhost' to numeric '127.0.0.1' so the bound address is never resolved
    differently at listen time. Supports IPv4 and IPv6 loopback (e.g. 127.0.0.1, ::1).
    """
    h = (host or "").strip().lower()
    if h == "localhost":
        return "127.0.0.1", socket.AF_INET
    try:
        ip = ipaddress.ip_address(h)
    except ValueError as exc:
        raise ValueError(f"invalid or non-loopback host {host!r}") from exc
    if not ip.is_loopback:
        raise ValueError(f"refusing to bind non-loopback host {host!r}")
    family = socket.AF_INET6 if ip.version == 6 else socket.AF_INET
    return str(ip), family


class UnsupportedModelError(ValueError):
    pass


class ModelCache:
    """Serves strictly the configured model (and its canonical aliases)."""

    def __init__(self, default_model: str, quantization: str | None, loader=None) -> None:
        self.canonical_model = MODEL_ALIASES.get(default_model.strip(), default_model.strip())
        self.default_model = default_model.strip()
        self.quantization = quantization
        self._loader = loader
        self._lock = threading.Lock()
        self._model = None

        self._allowed = {self.default_model, self.canonical_model}
        for alias, target in MODEL_ALIASES.items():
            if target == self.canonical_model:
                self._allowed.add(alias)

    def resolve(self, requested: str | None) -> str:
        name = (requested or "").strip()
        if not name:
            return self.canonical_model
        if name not in self._allowed:
            raise UnsupportedModelError(
                f"unsupported model {name!r}; this server only serves {self.canonical_model!r}"
            )
        return self.canonical_model

    def _load(self):
        if self._loader is not None:
            return self._loader(self.canonical_model, self.quantization)
        import onnx_asr

        kwargs = {}
        if self.quantization:
            kwargs["quantization"] = self.quantization
        return onnx_asr.load_model(self.canonical_model, **kwargs)

    def get(self, requested: str | None):
        resolved = self.resolve(requested)
        with self._lock:
            if self._model is None:
                self._model = self._load()
            return self._model, resolved


def parse_multipart(content_type: str, body: bytes) -> tuple[dict[str, str], bytes | None]:
    header = f"Content-Type: {content_type}\r\nMIME-Version: 1.0\r\n\r\n".encode("utf-8")
    msg = email.parser.BytesParser(policy=email.policy.default).parsebytes(header + body)
    fields: dict[str, str] = {}
    audio_bytes: bytes | None = None
    if msg.is_multipart():
        for part in msg.iter_parts():
            name = part.get_param("name", header="content-disposition")
            if not name:
                continue
            payload = part.get_payload(decode=True) or b""
            if name == "file":
                audio_bytes = payload
            else:
                fields[name] = payload.decode("utf-8", errors="replace").strip()
    return fields, audio_bytes


def make_handler(
    cache: ModelCache,
    infer_lock: threading.Lock,
    concurrency_sem: threading.BoundedSemaphore | None = None,
    timeout_sec: float = REQUEST_TIMEOUT_SEC,
):
    sem = concurrency_sem or threading.BoundedSemaphore(MAX_CONCURRENT_REQUESTS)

    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def setup(self) -> None:
            super().setup()
            self.request.settimeout(timeout_sec)

        def log_message(self, fmt: str, *args) -> None:
            pass

        def _send_json(self, code: int, payload: dict) -> None:
            raw = json.dumps(payload).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.send_header("Connection", "close")
            self.end_headers()
            self.wfile.write(raw)

        def do_GET(self) -> None:
            if self.path.split("?", 1)[0] == "/health":
                self._send_json(200, {
                    "message": "OK",
                    "model": cache.canonical_model,
                    "invocation_id": os.environ.get("INVOCATION_ID", ""),
                })
                return
            self._send_json(404, {"error": "not found"})

        def do_POST(self) -> None:
            if self.path.split("?", 1)[0] != "/v1/audio/transcriptions":
                self._send_json(404, {"error": "not found"})
                return

            # Bound concurrent request buffering BEFORE reading the request body.
            if not sem.acquire(blocking=False):
                self._send_json(503, {"error": "server busy"})
                return

            tmp_path: str | None = None
            try:
                raw_len = self.headers.get("Content-Length")
                if raw_len is None:
                    self._send_json(400, {"error": "missing Content-Length"})
                    return
                try:
                    length = int(raw_len.strip())
                except ValueError:
                    self._send_json(400, {"error": "invalid Content-Length"})
                    return
                if length <= 0:
                    self._send_json(400, {"error": "Content-Length must be positive"})
                    return
                if length > MAX_BODY_BYTES:
                    self._send_json(413, {"error": "request body exceeds 64 MiB limit"})
                    return

                body = self.rfile.read(length)
                if len(body) != length:
                    self._send_json(400, {"error": "truncated request body"})
                    return

                fields, audio_bytes = parse_multipart(self.headers.get("Content-Type", ""), body)
                if not audio_bytes:
                    self._send_json(400, {"error": "missing multipart audio file"})
                    return

                try:
                    model, resolved = cache.get(fields.get("model"))
                except UnsupportedModelError as exc:
                    self._send_json(400, {"error": str(exc)})
                    return

                with tempfile.NamedTemporaryFile(suffix=".wav", delete=False) as tf:
                    tmp_path = tf.name
                    tf.write(audio_bytes)

                with infer_lock:
                    text = model.recognize(tmp_path)
                if not isinstance(text, str):
                    text = str(text)
                self._send_json(200, {"text": text.strip(), "model": resolved})
            except TimeoutError:
                self._send_json(408, {"error": "request timed out"})
            except Exception as exc:
                self._send_json(500, {"error": str(exc)})
            finally:
                sem.release()
                if tmp_path and os.path.exists(tmp_path):
                    try:
                        os.unlink(tmp_path)
                    except OSError:
                        pass

    return Handler


def create_server(
    host: str,
    port: int,
    cache: ModelCache,
    concurrency_sem: threading.BoundedSemaphore | None = None,
    timeout_sec: float = REQUEST_TIMEOUT_SEC,
) -> ThreadingHTTPServer:
    """Create and bind a loopback-only ThreadingHTTPServer on the validated numeric address."""
    bind_ip, family = resolve_loopback_bind(host)

    class LoopbackThreadingHTTPServer(ThreadingHTTPServer):
        address_family = family

    handler = make_handler(cache, threading.Lock(), concurrency_sem=concurrency_sem, timeout_sec=timeout_sec)
    return LoopbackThreadingHTTPServer((bind_ip, port), handler)


def main() -> None:
    parser = argparse.ArgumentParser(description="cantrip local ONNX ASR server")
    parser.add_argument("--host", default=os.environ.get("CANTRIP_LOCAL_ASR_HOST", "127.0.0.1"))
    parser.add_argument("--port", type=int, default=int(os.environ.get("CANTRIP_LOCAL_ASR_PORT", "8786")))
    parser.add_argument(
        "--model",
        default=os.environ.get("CANTRIP_LOCAL_ASR_MODEL", "nemo-parakeet-tdt-0.6b-v3"),
    )
    parser.add_argument(
        "--quantization",
        default=os.environ.get("CANTRIP_LOCAL_ASR_QUANT", "int8"),
        help='ONNX quantization (e.g. "int8" or "" for fp32)',
    )
    args = parser.parse_args()

    try:
        bind_ip, _ = resolve_loopback_bind(args.host)
    except ValueError as exc:
        print(f"[cantrip-asr] {exc} (unauthenticated local server)", file=sys.stderr)
        sys.exit(2)

    quant = args.quantization.strip() or None
    cache = ModelCache(args.model, quant)
    print(f"[cantrip-asr] loading {cache.canonical_model} (quant={quant or 'fp32'})...", flush=True)
    cache.get(args.model)

    srv = create_server(args.host, args.port, cache)
    bound_host, bound_port = srv.server_address[:2]
    url_host = f"[{bound_host}]" if ":" in bound_host else bound_host
    print(f"[cantrip-asr] ready on http://{url_host}:{bound_port}", flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        srv.server_close()


if __name__ == "__main__":
    main()
