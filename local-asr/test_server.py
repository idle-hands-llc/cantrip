import errno
import http.client
import json
import socket
import threading
import unittest

import server


class FakeModel:
    def __init__(self, hold: threading.Event | None = None, entered: threading.Event | None = None):
        self.hold = hold
        self.entered = entered

    def recognize(self, path: str) -> str:
        if self.entered:
            self.entered.set()
        if self.hold:
            self.hold.wait(timeout=5)
        return "hello local parakeet"


def make_multipart(model: str, wav: bytes = b"RIFF0000WAVE") -> tuple[str, bytes]:
    boundary = "cantriptestboundary"
    parts = [
        f"--{boundary}\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\n{model}\r\n".encode(),
        f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.wav\"\r\nContent-Type: audio/wav\r\n\r\n".encode()
        + wav
        + b"\r\n",
        f"--{boundary}--\r\n".encode(),
    ]
    return f"multipart/form-data; boundary={boundary}", b"".join(parts)


class LocalASRServerTests(unittest.TestCase):
    def _start_server(self, fake_model: FakeModel, host: str = "127.0.0.1", max_conc: int = 2):
        load_calls = []

        def loader(name, quant):
            load_calls.append((name, quant))
            return fake_model

        cache = server.ModelCache("nemo-parakeet-tdt-0.6b-v3", "int8", loader=loader)
        sem = threading.BoundedSemaphore(max_conc)
        srv = server.create_server(host, 0, cache, concurrency_sem=sem)
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        self.addCleanup(srv.shutdown)
        self.addCleanup(srv.server_close)
        return srv, load_calls

    def test_bind_rejects_non_loopback_and_normalizes_localhost(self):
        cache = server.ModelCache("nemo-parakeet-tdt-0.6b-v3", "int8", loader=lambda *_: FakeModel())
        with self.assertRaises(ValueError):
            server.create_server("0.0.0.0", 0, cache)
        with self.assertRaises(ValueError):
            server.create_server("192.168.1.10", 0, cache)

        # localhost normalizes to numeric 127.0.0.1 at bind time
        srv, _ = self._start_server(FakeModel(), host="localhost")
        self.assertEqual(srv.server_address[0], "127.0.0.1")

        # IPv6 ::1 binds cleanly with AF_INET6 when IPv6 loopback is available
        try:
            srv6, _ = self._start_server(FakeModel(), host="::1")
        except OSError as exc:
            if exc.errno in (errno.EAFNOSUPPORT, errno.EADDRNOTAVAIL, errno.EPROTONOSUPPORT):
                self.skipTest(f"IPv6 loopback unavailable: {exc}")
            raise
        self.assertEqual(srv6.address_family, socket.AF_INET6)
        self.assertEqual(srv6.server_address[0], "::1")

    def test_rejects_arbitrary_model_and_accepts_alias(self):
        srv, load_calls = self._start_server(FakeModel())
        port = srv.server_address[1]

        ct, body = make_multipart("istupakov/parakeet-tdt-0.6b-v3-onnx")
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
        conn.request("POST", "/v1/audio/transcriptions", body=body, headers={"Content-Type": ct})
        resp = conn.getresponse()
        data = json.loads(resp.read())
        self.assertEqual(resp.status, 200)
        self.assertEqual(data["text"], "hello local parakeet")

        ct2, body2 = make_multipart("evil/arbitrary-hf-model")
        conn2 = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
        conn2.request("POST", "/v1/audio/transcriptions", body=body2, headers={"Content-Type": ct2})
        resp2 = conn2.getresponse()
        resp2.read()
        self.assertEqual(resp2.status, 400)
        self.assertEqual(len(load_calls), 1)

    def test_invalid_content_length_returns_400(self):
        srv, _ = self._start_server(FakeModel())
        port = srv.server_address[1]
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
        conn.putrequest("POST", "/v1/audio/transcriptions")
        conn.putheader("Content-Length", "not-a-number")
        conn.endheaders()
        resp = conn.getresponse()
        resp.read()
        self.assertEqual(resp.status, 400)

    def test_concurrency_limit_returns_503_before_reading_second_body(self):
        entered = threading.Event()
        hold = threading.Event()
        srv, _ = self._start_server(FakeModel(hold=hold, entered=entered), max_conc=1)
        port = srv.server_address[1]
        ct, body = make_multipart("nemo-parakeet-tdt-0.6b-v3")

        def first_req():
            c = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
            c.request("POST", "/v1/audio/transcriptions", body=body, headers={"Content-Type": ct})
            r = c.getresponse()
            r.read()

        t1 = threading.Thread(target=first_req)
        t1.start()
        self.assertTrue(entered.wait(timeout=3))

        # Send ONLY headers (declaring a 1 MiB body) WITHOUT sending any body bytes;
        # the server must return 503 immediately before attempting to buffer the body.
        with socket.create_connection(("127.0.0.1", port), timeout=3) as raw_sock:
            raw_sock.sendall(
                b"POST /v1/audio/transcriptions HTTP/1.1\r\n"
                b"Host: 127.0.0.1\r\n"
                b"Content-Type: multipart/form-data; boundary=x\r\n"
                b"Content-Length: 1048576\r\n\r\n"
            )
            buf = b""
            while b"\r\n" not in buf:
                chunk = raw_sock.recv(4096)
                if not chunk:
                    break
                buf += chunk
            status_line = buf.split(b"\r\n", 1)[0].decode("utf-8", errors="replace")
            self.assertIn("503", status_line)

        hold.set()
        t1.join(timeout=5)


if __name__ == "__main__":
    unittest.main()
