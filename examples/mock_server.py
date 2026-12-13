#!/usr/bin/env python3
"""Tiny in-memory JSON API for examples/sample-api (stdlib only).

    python3 examples/mock_server.py [port]   # default 8799

It is also a small OAuth 2.0 provider under /oauth (authorize, token, userinfo),
with the flows of https://www.oauth.com/playground/ plus client credentials and
password, for the requests in sample-api/oauth2. Demo only: nothing is kept.
Redirect URIs must be on this machine, except DEMO_REDIRECT, which brugo-pkce has
registered: it resolves nowhere, so only a client that watches the browser gets the code.
"""
import base64
import hashlib
import html
import json
import sys
import time
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qsl, urlencode, urlsplit

USERS = {
    1: {"id": 1, "name": "Grace Hopper", "email": "grace@example.com"},
    2: {"id": 2, "name": "Alan Turing", "email": "alan@example.com"},
    3: {"id": 3, "name": "Linus Torvalds", "email": "linus@example.com"},
}
PASSWORDS = {"kevin": "hunter2"}
TOKENS = set()

# OAuth client id -> secret. A public client has none and must use PKCE.
CLIENTS = {"brugo-pkce": None, "brugo-web": "web-secret", "brugo-machine": "machine-secret"}
DEMO_REDIRECT = "https://brugo.invalid/callback"
CODES = {}    # one-time authorization code -> what it was issued for
GRANTS = {}   # access token -> claims
REFRESH = {}  # refresh token -> claims
AUTHORIZE_FIELDS = ("response_type", "client_id", "redirect_uri", "scope", "state", "code_challenge", "code_challenge_method")


class Handler(BaseHTTPRequestHandler):
    def send(self, status, body=None):
        data = b"" if body is None else json.dumps(body).encode()
        self.send_response(status)
        if body is not None:
            self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def body(self):
        n = int(self.headers.get("Content-Length") or 0)
        try:
            return json.loads(self.rfile.read(n) or b"{}")
        except json.JSONDecodeError:
            return {}

    def form(self):
        n = int(self.headers.get("Content-Length") or 0)
        return dict(parse_qsl(self.rfile.read(n).decode()))

    def page(self, status, inner):
        data = ('<!doctype html><meta charset="utf-8"><title>Mock sign-in</title>'
                '<body style="font:16px sans-serif;max-width:26em;margin:3em auto">' + inner).encode()
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def authorize_problem(self, q):
        """Why this authorization request can't be served, or None."""
        if q.get("client_id") not in CLIENTS:
            return "unknown client_id"
        to = urlsplit(q.get("redirect_uri", ""))
        registered = q.get("redirect_uri") == DEMO_REDIRECT and q["client_id"] == "brugo-pkce"
        if not registered and (to.scheme != "http" or to.hostname not in ("127.0.0.1", "localhost", "::1")):
            return "redirect_uri must be on this machine (http://127.0.0.1 or http://localhost)"
        if q.get("response_type") != "code":
            return "only response_type=code is supported"
        if CLIENTS[q["client_id"]] is None and (not q.get("code_challenge") or q.get("code_challenge_method") != "S256"):
            return "this public client must use PKCE with S256"
        return None

    def authorize_page(self, q, note=""):
        hidden = "".join(f'<input type="hidden" name="{k}" value="{html.escape(q[k])}">' for k in AUTHORIZE_FIELDS if k in q)
        pkce = "with PKCE (S256)" if q.get("code_challenge") else "without PKCE"
        self.page(200, f"""<h2>Sign in to the mock provider</h2>
<p><b>{html.escape(q["client_id"])}</b> asks for <code>{html.escape(q.get("scope", "") or "no scope")}</code>, {pkce}.</p>
<p style="color:#b00">{note}</p>
<form method="post" action="/oauth/authorize">{hidden}
<p>User <input name="username" value="kevin"></p><p>Password <input name="password" type="password" value="hunter2"></p>
<p><button name="decision" value="allow">Allow</button> <button name="decision" value="deny">Deny</button></p></form>""")

    def redirect(self, to, params):
        self.send_response(302)
        self.send_header("Location", to + ("&" if "?" in to else "?") + urlencode(params))
        self.send_header("Content-Length", "0")
        self.end_headers()

    def approve(self):
        q = self.form()
        problem = self.authorize_problem(q)
        if problem:
            return self.page(400, f"<p>{html.escape(problem)}</p>")
        back = {"state": q["state"]} if "state" in q else {}
        if q.get("decision") != "allow":
            return self.redirect(q["redirect_uri"], {**back, "error": "access_denied"})
        if PASSWORDS.get(q.get("username")) != q.get("password"):
            return self.authorize_page(q, "Wrong user or password.")
        code = uuid.uuid4().hex
        CODES[code] = {**q, "expires": time.time() + 120}
        self.redirect(q["redirect_uri"], {**back, "code": code})

    def client(self, f):
        """The authenticated client id, or None. Credentials come in the header or the body."""
        cid, secret = f.get("client_id"), f.get("client_secret", "")
        auth = self.headers.get("Authorization", "")
        if auth.startswith("Basic "):
            try:
                cid, _, secret = base64.b64decode(auth[6:]).decode().partition(":")
            except ValueError:
                return None
        if cid not in CLIENTS or (CLIENTS[cid] is not None and CLIENTS[cid] != secret):
            return None
        return cid

    def issue(self, claims, refresh=True):
        token = uuid.uuid4().hex
        TOKENS.add(token)
        GRANTS[token] = claims
        body = {"access_token": token, "token_type": "Bearer", "expires_in": 3600, "scope": claims["scope"]}
        if refresh:
            body["refresh_token"] = uuid.uuid4().hex
            REFRESH[body["refresh_token"]] = claims
        self.send(200, body)

    def token(self):
        f = self.form()
        refuse = lambda error, why: self.send(400, {"error": error, "error_description": why})
        client, grant = self.client(f), f.get("grant_type")
        if not client:
            return self.send(401, {"error": "invalid_client", "error_description": "unknown client or wrong secret"})
        claims = {"client_id": client, "grant_type": grant, "scope": f.get("scope", "")}
        if grant == "authorization_code":
            code = CODES.pop(f.get("code", ""), None)
            if not code or code["client_id"] != client or code["expires"] < time.time():
                return refuse("invalid_grant", "the code is unknown, used, expired or another client's")
            if code["redirect_uri"] != f.get("redirect_uri"):
                return refuse("invalid_grant", "redirect_uri differs from the authorization request")
            if code.get("code_challenge"):
                digest = hashlib.sha256(f.get("code_verifier", "").encode()).digest()
                if base64.urlsafe_b64encode(digest).rstrip(b"=").decode() != code["code_challenge"]:
                    return refuse("invalid_grant", "code_verifier does not match the code_challenge")
            claims.update(sub=code["username"], scope=code.get("scope", ""), pkce=bool(code.get("code_challenge")))
        elif grant == "client_credentials":
            if CLIENTS[client] is None:
                return refuse("unauthorized_client", "a public client can't use client_credentials")
            claims["sub"] = client
        elif grant == "password":
            if PASSWORDS.get(f.get("username")) != f.get("password"):
                return refuse("invalid_grant", "bad user or password")
            claims["sub"] = f["username"]
        elif grant == "refresh_token":
            old = REFRESH.pop(f.get("refresh_token", ""), None)
            if not old or old["client_id"] != client:
                return refuse("invalid_grant", "unknown refresh token")
            claims = old
        else:
            return refuse("unsupported_grant_type", str(grant))
        self.issue(claims, refresh=claims["grant_type"] != "client_credentials")

    def authed(self):
        auth = self.headers.get("Authorization", "")
        if auth.removeprefix("Bearer ") in TOKENS:
            return True
        self.send(401, {"error": "missing or invalid bearer token"})
        return False

    def route(self):
        return self.path.split("?")[0].rstrip("/").split("/")[1:]

    def do_GET(self):
        p = self.route()
        if p == ["health"]:
            return self.send(200, {"status": "ok"})
        if p == ["oauth", "authorize"]:
            q = dict(parse_qsl(urlsplit(self.path).query))
            problem = self.authorize_problem(q)
            return self.page(400, f"<p>{html.escape(problem)}</p>") if problem else self.authorize_page(q)
        if not self.authed():
            return
        if p == ["oauth", "userinfo"]:
            token = self.headers.get("Authorization", "").removeprefix("Bearer ")
            claims = GRANTS.get(token)
            return self.send(200, claims) if claims else self.send(401, {"error": "not an OAuth token"})
        if p == ["users"]:
            return self.send(200, {"users": list(USERS.values()), "count": len(USERS)})
        if len(p) == 2 and p[0] == "users" and p[1].isdigit():
            u = USERS.get(int(p[1]))
            return self.send(200, u) if u else self.send(404, {"error": "user not found"})
        if p == ["admin", "stats"]:
            return self.send(200, {"total": len(USERS)})
        self.send(404, {"error": "not found"})

    def do_POST(self):
        p = self.route()
        if p == ["oauth", "authorize"]:
            return self.approve()
        if p == ["oauth", "token"]:
            return self.token()
        b = self.body()
        if p == ["auth", "token"]:
            if PASSWORDS.get(b.get("username")) != b.get("password"):
                return self.send(401, {"error": "bad credentials"})
            tok = uuid.uuid4().hex
            TOKENS.add(tok)
            return self.send(200, {"token": tok, "expiresIn": 3600})
        if not self.authed():
            return
        if p == ["users"]:
            uid = max(USERS, default=0) + 1
            USERS[uid] = {"id": uid, "name": b.get("name"), "email": b.get("email")}
            return self.send(201, USERS[uid])
        self.send(404, {"error": "not found"})

    def do_DELETE(self):
        p = self.route()
        if not self.authed():
            return
        if len(p) == 2 and p[0] == "users" and p[1].isdigit():
            return self.send(204) if USERS.pop(int(p[1]), None) else self.send(404, {"error": "user not found"})
        self.send(404, {"error": "not found"})

    def log_message(self, *_):
        pass


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8799
    print(f"mock API on http://127.0.0.1:{port}")
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
