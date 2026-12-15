"""Tiny sample REST API for testing sparekey. Requires a bearer token and logs
every request line it receives, so tests can check what sparekey forwarded."""
import email, email.policy, hashlib, json, os, struct, sys, zlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

TOKEN = os.environ.get("NOTES_TOKEN", "dummy-notes-token-123")
NOTES = {"1": {"id": "1", "text": "buy milk"}, "2": {"id": "2", "text": "call Lena"}}
SPEC = {
    "openapi": "3.0.3", "info": {"title": "Notes API", "version": "1.0"},
    "servers": [{"url": "http://notes-api:9000"}],
    "paths": {
        "/notes": {"get": {"summary": "List notes"}, "post": {"summary": "Create a note", "requestBody": {"content": {}}}},
        "/notes/{id}": {"parameters": [{"name": "id", "in": "path", "required": True}],
                        "get": {"summary": "Get a note"}, "put": {"summary": "Replace a note"}, "delete": {"summary": "Delete a note"}},
        "/admin/users": {"get": {"summary": "List users (sensitive)"}},
        "/echo": {"get": {"summary": "Echo request headers"}},
        "/redirect": {"get": {"summary": "Redirects elsewhere"}},
        "/big": {"get": {"summary": "Large response"}},
        "/errors/{code}": {"get": {"summary": "Answers with an error status"}},
        "/leak/{how}": {"get": {"summary": "Echoes the token in a disguised form"}},
        "/files": {"post": {"summary": "Upload a file (raw body or multipart)"}},
        "/files/{id}": {"get": {"summary": "Download a file"}},
        "/files/{id}/info": {"get": {"summary": "What the API received for a file"}},
        "/images/{id}": {"get": {"summary": "A PNG image"}},
    },
}

def png(w, h, rgb):
    """A plain PNG without any imaging library."""
    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
    rows = b"".join(b"\x00" + bytes(rgb) * w for _ in range(h))
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(rows)) + chunk(b"IEND", b"")

# Files the API holds: id -> (type, name, bytes, form fields)
FILES = {
    "1": ("model/stl", "cube.stl", b"solid cube\x00\x01\x02" + bytes(range(256)) * 40, {}),
    "leaky": ("application/octet-stream", "leaky.bin", b"\x00\x01" + TOKEN.encode() + b"\x00tail", {}),
}

class H(BaseHTTPRequestHandler):
    def log_message(self, fmt, *a):
        sys.stdout.write("REQ %s %s\n" % (self.command, self.path)); sys.stdout.flush()

    def send(self, code, obj, headers=None):
        b = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("X-RateLimit-Remaining", "99")
        self.send_header("Set-Cookie", "session=leak")
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def authed(self):
        if self.headers.get("Authorization") != "Bearer " + TOKEN:
            self.send(401, {"error": "bad token"})
            return False
        return True

    def route(self):
        p = self.path.split("?")[0]
        if p == "/openapi.json":
            return self.send(200, SPEC)
        if p == "/public/part.stl":  # a file anyone can download, for file URLs
            return self.raw(200, "model/stl", b"solid part\n" + bytes(range(256)) * 8)
        if not self.authed():
            return
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0)) if self.command in ("POST", "PUT", "PATCH") else b""
        parts = [x for x in p.split("/") if x]
        if parts in (["me"], ["api", "v1", "me"]):
            return self.send(200, {"user": "demo"})
        if parts == ["notes"]:
            if self.command == "GET":
                return self.send(200, list(NOTES.values()))
            if self.command == "POST":
                d = json.loads(body or b"{}"); nid = str(len(NOTES) + 1)
                NOTES[nid] = {"id": nid, "text": d.get("text", "")}
                return self.send(201, NOTES[nid])
        if len(parts) == 2 and parts[0] == "notes":
            n = NOTES.get(parts[1])
            if self.command == "GET":
                return self.send(200, n) if n else self.send(404, {"error": "not found"})
            if self.command == "DELETE":
                NOTES.pop(parts[1], None); return self.send(200, {"deleted": parts[1]})
            if self.command == "PUT":
                NOTES[parts[1]] = {"id": parts[1], "text": json.loads(body or b"{}").get("text", "")}; return self.send(200, NOTES[parts[1]])
        if parts == ["admin", "users"]:
            return self.send(200, [{"user": "root", "password_hash": "xyz"}])
        if parts == ["echo"]:
            # a careless API that echoes the credential back
            return self.send(200, {"headers": dict(self.headers)}, {"X-Debug-Auth": self.headers.get("Authorization", "")})
        if parts == ["redirect"]:
            return self.send(302, {"to": "elsewhere"}, {"Location": "http://evil.example/steal"})
        if parts == ["big"]:
            return self.send(200, {"data": "x" * 200000})
        if len(parts) == 2 and parts[0] == "errors":
            return self.error_case(parts[1])
        if len(parts) == 2 and parts[0] == "leak":
            return self.leak(parts[1])
        if parts == ["files"] and self.command == "POST":
            return self.upload(body)
        if len(parts) == 2 and parts[0] == "files" and parts[1] in FILES:
            t, name, data, _ = FILES[parts[1]]
            return self.raw(200, t, data, {"Content-Disposition": 'attachment; filename="%s"' % name})
        if len(parts) == 3 and parts[0] == "files" and parts[2] == "info" and parts[1] in FILES:
            t, name, data, fields = FILES[parts[1]]
            return self.send(200, {"type": t, "name": name, "size": len(data), "sha256": hashlib.sha256(data).hexdigest(),
                                   "has_token": TOKEN.encode() in data, "fields": fields})
        if len(parts) == 2 and parts[0] == "images":
            return self.raw(200, "image/png", png(8, 8, (200, 30, 30)))
        self.send(404, {"error": "no route", "path": p})

    def upload(self, body):
        ct = self.headers.get("Content-Type", "")
        fid = str(len(FILES) + 1)
        if ct.startswith("multipart/"):
            msg = email.message_from_bytes(b"Content-Type: " + ct.encode() + b"\r\n\r\n" + body, policy=email.policy.HTTP)
            fields, got = {}, None
            for part in msg.iter_parts():
                name = part.get_param("name", header="content-disposition")
                if part.get_filename():
                    got = (part.get_content_type(), part.get_filename(), part.get_payload(decode=True))
                else:
                    fields[name] = part.get_payload(decode=True).decode()
            if not got:
                return self.send(400, {"error": "no file part"})
            FILES[fid] = got + (fields,)
        else:
            FILES[fid] = (ct, "", body, {})
        return self.send(201, {"id": fid, "size": len(FILES[fid][2])})

    def raw(self, code, ctype, data, headers=None):
        self.send_response(code)
        if ctype:
            self.send_header("Content-Type", ctype)
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def error_case(self, c):
        if c == "422":
            return self.send(422, {"message": "The given data was invalid.", "errors": {"amount": ["The amount must be positive."], "date": ["The date field is required."]}})
        if c == "429":
            return self.send(429, {"message": "Too Many Attempts."}, {"Retry-After": "30"})
        if c == "503":
            return self.raw(503, "text/html", b"<html><head><title>503 Service Unavailable</title></head><body>at /srv/app/server.py line 12</body></html>")
        if c == "405":
            return self.send(405, {"error": "method not allowed"}, {"Allow": "GET, POST"})
        if c == "notjson":
            return self.raw(200, "application/json", b"<html>oops</html>")
        if c == "empty":
            return self.raw(200, "application/json", b"")
        if c.isdigit():
            return self.send(int(c), {"error": "status " + c})
        self.send(404, {"error": "no such case"})

    def leak(self, how):
        t = TOKEN
        if how == "unicode":
            return self.raw(200, "application/json", ('{"t":"' + "".join("\\u%04x" % ord(ch) for ch in t) + '"}').encode())
        if how == "cap":  # the token straddles the 16 KB response cap
            return self.raw(200, "text/plain", ("a" * (16384 - 10) + t + "b" * 100).encode())
        if how == "hex":
            return self.send(200, {"t": t.encode().hex()})
        self.send(404, {"error": "no such case"})

    do_GET = do_POST = do_PUT = do_DELETE = do_PATCH = route

ThreadingHTTPServer(("0.0.0.0", 9000), H).serve_forever()
