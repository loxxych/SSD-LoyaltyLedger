"""Check bonus operations on a clean local LoyaltyLedger test instance."""

import json
import sys
import time
from decimal import Decimal
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import Request, urlopen

base_url = sys.argv[1].rstrip("/")
if urlsplit(base_url).hostname != "127.0.0.1":
    raise SystemExit("Use the isolated Compose stand on 127.0.0.1.")

token = ""


def call(method, path, expected_status, body=None, content_type="application/json", log=True):
    headers = {"Content-Type": content_type}
    if token:
        headers["Authorization"] = token
    request = Request(base_url + path, data=body, headers=headers, method=method)
    try:
        response = urlopen(request, timeout=5)
    except HTTPError as error:
        response = error
    with response:
        if response.code != expected_status:
            raise RuntimeError(f"{method} {path}: HTTP {response.code}, expected {expected_status}")
        if log:
            print(f"{method} {path}: HTTP {response.code}")
        return response.headers, response.read()


def balance(log=True):
    _, body = call("GET", "/api/user/balance", 200, log=log)
    return json.loads(body, parse_float=Decimal)


def withdraw(amount, expected_status):
    payload = json.dumps({"order": "12345678903", "sum": amount}).encode()
    call("POST", "/api/user/balance/withdraw", expected_status, payload)


call("GET", "/readyz", 200)
headers, _ = call(
    "POST", "/api/user/register", 200,
    b'{"login":"ek3-bonus-user","password":"ek3-fixture-test-password"}',
)
token = headers.get("Authorization")
if not token:
    raise RuntimeError("Registration did not return a test session.")
if balance()["current"] != 0:
    raise RuntimeError("Expected a fresh account with zero balance.")

number = b"79927398713"
call("POST", "/api/user/orders", 202, number, "text/plain")
deadline = time.monotonic() + 20
while balance(log=False)["current"] == 0 and time.monotonic() < deadline:
    time.sleep(0.25)
if balance()["current"] != Decimal("50.00"):
    raise RuntimeError("Expected accrual of 50.00.")
call("POST", "/api/user/orders", 200, number, "text/plain")
if balance()["current"] != Decimal("50.00"):
    raise RuntimeError("Repeated submission changed the accrual.")
print("Accrual and repeated submission: 50.00")

withdraw(20, 200)
withdraw(20, 200)
withdraw(21, 409)
actual = balance()
if actual["current"] != Decimal("30.00") or actual["withdrawn"] != Decimal("20.00"):
    raise RuntimeError("Expected balance 30.00 and total withdrawn 20.00.")
_, body = call("GET", "/api/user/withdrawals", 200)
history = json.loads(body, parse_float=Decimal)
if len(history) != 1 or history[0]["order"] != "12345678903" or history[0]["sum"] != Decimal("20.00"):
    raise RuntimeError("Expected exactly one withdrawal for 20.00 in the history.")
print("Withdrawal and retry: balance 30.00, withdrawn 20.00, history contains 1 entry")
print("PASS")
