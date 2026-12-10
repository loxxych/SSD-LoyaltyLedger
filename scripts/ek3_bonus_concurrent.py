"""Verify concurrent retries through the API on a fresh isolated Compose stand."""

import http.client
import json
import sys
import time
from concurrent.futures import ThreadPoolExecutor
from decimal import Decimal
from threading import Barrier
from urllib.parse import urlsplit


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def request(port, method, path, *, token=None, body=None, content_type="application/json"):
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
    headers = {"Content-Type": content_type}
    if token is not None:
        headers["Authorization"] = token
    try:
        connection.request(method, path, body=body, headers=headers)
        response = connection.getresponse()
        return response.status, response.getheader("Authorization"), response.read()
    finally:
        connection.close()


def main(base_url):
    target = urlsplit(base_url)
    require(
        target.scheme == "http" and target.hostname == "127.0.0.1" and target.port
        and not (target.username or target.password or target.query or target.fragment)
        and target.path in ("", "/"),
        "Use the fresh isolated Compose stand at http://127.0.0.1:PORT.",
    )
    port = target.port
    require(request(port, "GET", "/readyz")[0] == 200, "Stand is not ready.")

    credentials = b'{"login":"ek3-parallel-demo","password":"ek3-local-demo-password"}'
    register_code, first_token, _ = request(port, "POST", "/api/user/register", body=credentials)
    require(register_code == 200 and first_token, "Expected registration on a clean test database.")
    login_code, second_token, _ = request(port, "POST", "/api/user/login", body=credentials)
    require(
        login_code == 200 and second_token and first_token != second_token,
        "Expected two distinct sessions for the same test account.",
    )

    def balance():
        code, _, body = request(port, "GET", "/api/user/balance", token=first_token)
        require(code == 200, f"Balance lookup failed with HTTP {code}.")
        return json.loads(body, parse_float=Decimal)

    code, _, _ = request(
        port, "POST", "/api/user/orders", token=first_token,
        body=b"79927398713", content_type="text/plain",
    )
    require(code == 202, f"Order submission returned HTTP {code}.")
    deadline = time.monotonic() + 20
    initial = balance()
    while initial["current"] == 0 and time.monotonic() < deadline:
        time.sleep(0.25)
        initial = balance()
    require(initial["current"] == 50 and initial["withdrawn"] == 0, "Incorrect initial balance.")
    history_path = "/api/user/withdrawals"
    require(request(port, "GET", history_path, token=first_token)[0] == 204, "History is not empty.")
    print("Before: balance 50.00, total withdrawn 0.00, history empty")

    gate = Barrier(2, timeout=10)
    payload = b'{"order":"12345678903","sum":20}'

    def submit_retry(token):
        gate.wait()
        started = time.monotonic()
        status, _, _ = request(port, "POST", "/api/user/balance/withdraw", token=token, body=payload)
        return status, started, time.monotonic()

    with ThreadPoolExecutor(max_workers=2) as pool:
        first = pool.submit(submit_retry, first_token)
        second = pool.submit(submit_retry, second_token)
        results = [first.result(), second.result()]

    statuses = [result[0] for result in results]
    overlap = max(result[1] for result in results) < min(result[2] for result in results)
    print(f"Concurrent client requests: {statuses}; measured client intervals overlap: {overlap}")
    require(overlap, "Client intervals did not overlap. Repeat on a fresh stand.")
    require(statuses == [200, 200], "Both identical requests should return HTTP 200.")
    final = balance()
    code, _, body = request(port, "GET", history_path, token=second_token)
    require(code == 200, f"History lookup failed with HTTP {code}.")
    history = json.loads(body, parse_float=Decimal)
    require(final["current"] == 30 and final["withdrawn"] == 20, "Incorrect final balance.")
    require(len(history) == 1, f"Expected one history entry, got {len(history)}.")
    require(
        history[0]["order"] == "12345678903" and history[0]["sum"] == 20,
        "Unexpected order or amount in withdrawal history.",
    )
    print("After: balance 30.00, total withdrawn 20.00, history contains one entry for 20.00")
    print("PASS")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("Usage: python3 scripts/ek3_bonus_concurrent.py http://127.0.0.1:PORT")
    main(sys.argv[1])
