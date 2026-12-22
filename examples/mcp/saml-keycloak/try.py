#!/usr/bin/env python3
"""Sign in to the MCP server over SAML, as alice, bob and carol.

It does the steps of an MCP client and a browser: find the authorization
server, sign in through the SAML login, get an OAuth token, list the tools and
call one write tool. It needs only the Python standard library.
"""

import base64
import hashlib
import html.parser
import http.cookiejar
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request

MCP = "http://localhost:8090/mcp"
REDIRECT = "http://127.0.0.1/callback"
WANT = {"alice": "write", "bob": "read", "carol": "none"}


class Form(html.parser.HTMLParser):
    """The first form of a page: its action and its fields."""

    def __init__(self, page):
        super().__init__()
        self.action, self.fields = None, {}
        self.feed(page)

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "form" and self.action is None:
            self.action = a["action"]
        elif tag == "input" and a.get("name"):
            self.fields[a["name"]] = a.get("value") or ""


class Stop(urllib.request.HTTPRedirectHandler):
    """Follow redirects, but stop at the redirect URL of the client."""

    def redirect_request(self, req, fp, code, msg, headers, url):
        if url.startswith(REDIRECT):
            raise Done(url)
        return super().redirect_request(req, fp, code, msg, headers, url)


class Done(Exception):
    pass


def get_json(url, data=None):
    body = urllib.parse.urlencode(data).encode() if data else None
    with urllib.request.urlopen(url, body) as r:
        return json.load(r)


def sign_in(auth, resource, user):
    """The OAuth authorization code flow with PKCE, with the SAML login."""
    verifier = base64.urlsafe_b64encode(os.urandom(32)).rstrip(b"=")
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier).digest()).rstrip(b"=")
    url = auth["authorization_endpoint"] + "?" + urllib.parse.urlencode({
        "client_id": "mcp-client", "response_type": "code", "redirect_uri": REDIRECT,
        "scope": "openid email", "resource": resource, "code_challenge": challenge.decode(),
        "code_challenge_method": "S256", "kc_idp_hint": "company"})
    # As a browser does, send the "Secure" cookies also to http://localhost.
    jar = http.cookiejar.CookieJar(http.cookiejar.DefaultCookiePolicy(secure_protocols=("http", "https")))
    browser = urllib.request.build_opener(Stop, urllib.request.HTTPCookieProcessor(jar))
    data, saml = None, False
    try:
        for _ in range(8):
            with browser.open(url, data) as r:
                url, page = r.url, r.read().decode()
            form = Form(page)
            if form.action is None:
                sys.exit(f"{user}: no form on {url}:\n{page[:2000]}")
            if "username" in form.fields:
                form.fields.update(username=user, password=user)
            saml = saml or "SAMLResponse" in form.fields
            url = urllib.parse.urljoin(url, form.action)
            data = urllib.parse.urlencode(form.fields).encode()
        sys.exit(f"{user}: the sign-in does not end")
    except Done as done:
        query = urllib.parse.parse_qs(urllib.parse.urlparse(str(done)).query)
    if not saml:
        sys.exit(f"{user}: the sign-in did not use SAML")
    return get_json(auth["token_endpoint"], {
        "grant_type": "authorization_code", "client_id": "mcp-client", "code": query["code"][0],
        "redirect_uri": REDIRECT, "code_verifier": verifier.decode()})["access_token"]


def rpc(token, method, params):
    req = urllib.request.Request(MCP, json.dumps(
        {"jsonrpc": "2.0", "id": 1, "method": method, "params": params}).encode(), {
            "Content-Type": "application/json", "Accept": "application/json, text/event-stream",
            "Mcp-Protocol-Version": "2025-06-18", "Authorization": "Bearer " + token})
    with urllib.request.urlopen(req) as r:
        body = r.read().decode()
    return json.loads(body.split("data: ", 1)[-1])


def role_of(token):
    """The role that the MCP server gives, from the tools and one write call."""
    try:
        tools = [t["name"] for t in rpc(token, "tools/list", {})["result"]["tools"]]
    except urllib.error.HTTPError as e:
        if e.code == 403:
            return "none", 0
        raise
    out = rpc(token, "tools/call", {"name": "reset_stats", "arguments": {"signal": "traces"}})
    changed = "result" in out and not out["result"].get("isError")
    if changed != ("reset_stats" in tools):
        sys.exit(f"the tool list and the call do not agree: {out}")
    return ("write" if changed else "read"), len(tools)


def main():
    meta = get_json("http://localhost:8090/.well-known/oauth-protected-resource/mcp")
    auth = get_json(meta["authorization_servers"][0] + "/.well-known/openid-configuration")
    ok = True
    for user, want in WANT.items():
        role, tools = role_of(sign_in(auth, meta["resource"], user))
        print(f"{user}: role {role}, {tools} tools")
        ok = ok and role == want
    if not ok:
        sys.exit(f"wrong roles, want {WANT}")


if __name__ == "__main__":
    main()
