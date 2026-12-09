"""Send the documented API requests through a local ZAP passive proxy."""

import http.client
import json
import os
import time
from datetime import datetime, timezone
from pathlib import Path
from urllib.parse import urlencode


TARGET = "http://127.0.0.1:8080"
PROXY = "http://127.0.0.1:8090"
API_KEY = os.environ["M3_ZAP_API_KEY"]
OUTPUT = Path(os.environ["M3_OUTPUT_DIR"])


def zap(component, operation, name, **parameters):
    connection = http.client.HTTPConnection("127.0.0.1", 8090, timeout=15)
    try:
        path = f"/JSON/{component}/{operation}/{name}/?{urlencode(parameters)}"
        connection.request("GET", path, headers={"X-ZAP-API-Key": API_KEY})
        response = connection.getresponse()
        if response.status != 200:
            raise RuntimeError(f"ZAP {name}: HTTP {response.status}")
        return json.load(response)
    finally:
        connection.close()


def main():
    started = datetime.now(timezone.utc).isoformat()
    version = zap("core", "view", "version")["version"]
    zap("core", "action", "setMode", mode="safe")
    if zap("core", "view", "mode")["mode"].lower() != "safe":
        raise RuntimeError("ZAP is not in Safe mode")

    traffic = []
    tokens = {}
    passwords = {"user": "m3-local-user-password", "admin": os.environ["M3_ADMIN_PASSWORD"]}

    def request(method, path, expected, role="anonymous", body=None):
        headers = {}
        if role in tokens:
            headers["Authorization"] = f"Bearer {tokens[role]}"
        if isinstance(body, dict):
            headers["Content-Type"] = "application/json"
            body = json.dumps(body)
        elif body is not None:
            headers["Content-Type"] = "text/plain"
        connection = http.client.HTTPConnection("127.0.0.1", 8090, timeout=15)
        try:
            connection.request(method, TARGET + path, body=body, headers=headers)
            response = connection.getresponse()
            raw = response.read()
            traffic.append({"method": method, "path": path, "role": role, "status": response.status})
            if response.status != expected:
                raise RuntimeError(f"{method} {path}, {role}: expected {expected}, got {response.status}")
            if response.getheader("Content-Type", "").startswith("application/json"):
                return json.loads(raw)
        finally:
            connection.close()

    request("GET", "/healthz", 200)
    request("GET", "/readyz", 200)
    request("GET", "/api/user/balance", 401)
    user_credentials = {"login": "m3-user", "password": passwords["user"]}
    request("POST", "/api/user/register", 200, body=user_credentials)
    tokens["user"] = request("POST", "/api/user/login", 200, body=user_credentials)["token"]
    tokens["admin"] = request("POST", "/api/user/login", 200, body={
        "login": "m3-admin", "password": passwords["admin"],
    })["token"]

    profile = request("GET", "/api/user/me", 200, "user")
    if profile["id"] != 2 or profile["role"] != "user":
        raise RuntimeError("Expected the fixture owner to be the first registered user")
    if request("GET", "/api/user/me", 200, "admin")["role"] != "admin":
        raise RuntimeError("Expected the administrator to have the admin role")
    request("GET", "/api/admin/users", 403, "user")

    request("POST", "/api/user/orders", 202, "user", "79927398713")
    for _ in range(25):
        balance = request("GET", "/api/user/balance", 200, "user")
        if balance == {"current": 50, "withdrawn": 0}:
            break
        time.sleep(0.5)
    else:
        raise RuntimeError("Fixture order did not accrue 50 points")
    request("GET", "/api/user/orders", 200, "user")
    request("POST", "/api/user/balance/withdraw", 200, "user", {"order": "12345678903", "sum": 20})
    request("GET", "/api/user/withdrawals", 200, "user")
    for path in ("users", "orders", "stats", "stats/export"):
        request("GET", f"/api/admin/{path}", 200, "admin")
    request("POST", "/api/stats/export", 200, "admin")
    request("PATCH", "/api/admin/users/2/block", 204, "admin", {"blocked": True})
    request("GET", "/api/user/me", 401, "user")
    request("PATCH", "/api/admin/users/2/block", 204, "admin", {"blocked": False})

    for _ in range(60):
        queued = int(zap("pscan", "view", "recordsToScan")["recordsToScan"])
        if queued == 0:
            break
        time.sleep(1)
    else:
        raise RuntimeError("ZAP passive scan queue did not drain")

    history = zap("core", "view", "messages", baseurl=TARGET)["messages"]
    # ZAP creates type 0 entries for parent nodes in its site tree.
    proxied = [message for message in history if str(message["type"]) == "1"]
    expected = [(entry["method"], TARGET + entry["path"], entry["status"]) for entry in traffic]
    recorded = []
    for message in proxied:
        method, url, _ = message["requestHeader"].splitlines()[0].split()
        status = int(message["responseHeader"].splitlines()[0].split()[1])
        recorded.append((method, url, status))
    if recorded != expected:
        raise RuntimeError("ZAP proxy history differs from the expected API traffic")
    addons = zap("autoupdate", "view", "installedAddons")["installedAddons"]
    alerts = zap("alert", "view", "alerts", baseurl=TARGET)
    raw_alerts = json.dumps(alerts, ensure_ascii=False, indent=2)
    if any(value in raw_alerts for value in [*tokens.values(), *passwords.values(), API_KEY]):
        raise RuntimeError("ZAP alerts contain test credentials and require redaction")

    OUTPUT.mkdir(parents=True, exist_ok=True)
    (OUTPUT / "zap-alerts.json").write_text(raw_alerts + "\n", encoding="utf-8")
    metadata = {"started_at_utc": started, "finished_at_utc": datetime.now(timezone.utc).isoformat(),
                "target": TARGET, "proxy": PROXY, "version": version, "mode": "safe",
                "messages": len(proxied), "history_entries": len(history), "records_to_scan": queued,
                "traffic": traffic, "addons": {item["id"]: item["version"] for item in addons}}
    (OUTPUT / "zap-run.json").write_text(json.dumps(metadata, indent=2) + "\n", encoding="utf-8")
    print(f"ZAP {version}: {len(proxied)} messages, {len(alerts['alerts'])} alerts, queue {queued}")


if __name__ == "__main__":
    main()
