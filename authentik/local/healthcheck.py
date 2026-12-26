"""Healthy once the blueprints are applied: the services read the OIDC settings when they start, and exit without them."""

from urllib.request import Request, urlopen

BASE = "http://localhost:9100"

urlopen(f"{BASE}/application/o/cookbook-web/.well-known/openid-configuration", timeout=5)
# The token comes from local-dev.yaml, so this fails until that is applied as well.
urlopen(Request(f"{BASE}/api/v3/core/users/me/", headers={"Authorization": "Bearer local-dev-only"}), timeout=5)
