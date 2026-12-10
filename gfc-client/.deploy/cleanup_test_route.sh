#!/bin/sh
B=http://127.0.0.1:8080/api/v1
export GFC_TOKEN=$(curl -s -X POST $B/auth/login -H 'Content-Type: application/json' -d '{"username":"admin","password":"Wgh@125434"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
echo "=== ip rule BEFORE cleanup ==="
ip rule show | grep -E 'fwmark|lookup 2022' || echo "(MISSING!)"
echo "=== current routes ==="
curl -s -H "Authorization: Bearer $GFC_TOKEN" $B/network/routes; echo
python3 - <<'PY'
import json,urllib.request,os
tok=os.environ["GFC_TOKEN"]
H={"Authorization":"Bearer "+tok}
data=json.load(urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8080/api/v1/network/routes",headers=H)))
def is_test(r):
    d=str(r.get("destination","")); t=str(r.get("target",""))
    return d.startswith("10.10.0.0") or t=="10.10.0.0"
routes=[r for r in data.get("routes",[]) if not is_test(r)]
body=json.dumps({"routes":routes}).encode()
req=urllib.request.Request("http://127.0.0.1:8080/api/v1/network/routes",data=body,headers={**H,"Content-Type":"application/json"},method="PUT")
print("cleanup result:", urllib.request.urlopen(req).read().decode()[:300])
PY
echo "=== wait for reload ==="; sleep 8
echo "=== ip rule AFTER cleanup ==="
ip rule show | grep -E 'fwmark|lookup 2022' || echo "(MISSING!)"
echo "=== biz dns check ==="; nslookup baidu.com 127.0.0.1 2>&1 | grep -A1 Name | head -2
