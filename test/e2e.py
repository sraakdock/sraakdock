#!/usr/bin/env python3
"""End-to-end checks against a real installation. It creates and deletes apps.

  SD_ROOT=dock.example.com SD_PASSWORD=... python3 test/e2e.py [stage ...]

SD_DASHBOARD  dashboard domain (default: the root domain)
SD_RESOLVE    send every domain under SD_ROOT to this IP, bypassing DNS
SD_INSECURE   set to 1 for Let's Encrypt staging certificates
SD_GIT_SSH    ssh repository URL, with SD_GIT_KEY pointing at a private key
SD_GIT_HTTPS  http(s) repository URL, with SD_GIT_USER and SD_GIT_PASSWORD
SD_NODE_HOST  second server for the cluster stage, with SD_NODE_KEY
"""
import base64, io, json, os, socket, ssl, sys, tarfile, time, urllib.error, urllib.request, uuid

ROOT = os.environ["SD_ROOT"]
DASH = os.environ.get("SD_DASHBOARD", ROOT)
PASSWORD = os.environ["SD_PASSWORD"]
RESOLVE = os.environ.get("SD_RESOLVE")
TOKEN = ""
FAILED = []

if RESOLVE:
    real = socket.getaddrinfo
    def fake(host, *a, **k):
        return real(RESOLVE if host == ROOT or str(host).endswith("." + ROOT) else host, *a, **k)
    socket.getaddrinfo = fake

CTX = ssl.create_default_context()
if os.environ.get("SD_INSECURE") == "1":
    CTX.check_hostname, CTX.verify_mode = False, ssl.CERT_NONE


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a):
        return None


OPENER = urllib.request.build_opener(urllib.request.HTTPSHandler(context=CTX), NoRedirect)


def fetch(url, method="GET", body=None, headers=None, timeout=900):
    req = urllib.request.Request(url, data=body, method=method, headers=headers or {})
    try:
        with OPENER.open(req, timeout=timeout) as res:
            return res.status, res.read().decode(errors="replace"), res.headers
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(errors="replace"), e.headers


def api(method, path, data=None, expect=200, headers=None, raw=None):
    h = {"Authorization": "Bearer " + TOKEN} if TOKEN else {}
    body = raw
    if data is not None:
        body, h["Content-Type"] = json.dumps(data).encode(), "application/json"
    h.update(headers or {})
    status, text, _ = fetch(f"https://{DASH}/api/v1{path}", method, body, h)
    if status != expect:
        raise AssertionError(f"{method} {path}: {status} {text[:400]}")
    return json.loads(text)


def check(name, fn):
    try:
        fn()
        print("PASS", name, flush=True)
    except Exception as e:
        FAILED.append(name)
        print("FAIL", name, "->", e, flush=True)


def eventually(fn, seconds=90):
    end = time.time() + seconds
    while True:
        try:
            return fn()
        except Exception:
            if time.time() > end:
                raise
            time.sleep(3)


def page(url, contains=None, status=200, headers=None):
    def once():
        got, text, hdrs = fetch(url, headers=headers, timeout=15)
        assert got == status, f"{url}: status {got}, want {status}: {text[:200]}"
        assert contains is None or contains in text, f"{url}: {contains!r} not in {text[:200]!r}"
        return hdrs
    return eventually(once)


def wait_build(app, version, want="success"):
    end = time.time() + 900
    while time.time() < end:
        res = api("GET", f"/apps/{app}/builds/{version}")
        if res["build"]["status"] in ("success", "failed"):
            assert res["build"]["status"] == want, f"build {want} expected:\n{res['log'][-1500:]}"
            return res
        time.sleep(3)
    raise AssertionError("build timed out")


def deploy(app, kind, content="", want="success"):
    b = api("POST", f"/apps/{app}/deploy", {"type": kind, "content": content})
    return wait_build(app, b["version"], want)


def tarball(files):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tar:
        for name, text in files.items():
            data = text.encode()
            info = tarfile.TarInfo(name)
            info.size = len(data)
            tar.addfile(info, io.BytesIO(data))
    boundary = uuid.uuid4().hex
    body = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.tgz\"\r\n"
            "Content-Type: application/gzip\r\n\r\n").encode() + buf.getvalue() + f"\r\n--{boundary}--\r\n".encode()
    return body, {"Content-Type": "multipart/form-data; boundary=" + boundary}


def upload(app, files, headers=None, want="success"):
    body, h = tarball(files)
    h.update(headers or {})
    b = api("POST", f"/apps/{app}/deploy", raw=body, headers=h)
    return b["version"]


def site(text):
    return f"FROM nginx:1.29-alpine\nRUN echo '{text}' > /usr/share/nginx/html/index.html\n"


KEYS = ["projectId", "description", "tags", "instanceCount", "notExposed", "containerHttpPort", "forceSsl", "websocket",
        "nodeId", "envVars", "volumes", "ports", "redirectDomain", "redirectCode", "nginxTemplate", "serviceOverride",
        "definitionPath"]


def update(app, expect=200, **changes):
    cur = api("GET", f"/apps/{app}")
    body = {k: cur[k] for k in KEYS}
    body["basicAuth"] = {"user": cur["basicAuth"]["user"], "password": ""} if cur["basicAuth"] else None
    g = cur["git"]
    body["git"] = {"repo": g["repo"], "branch": g["branch"], "user": g["user"], "password": "", "sshKey": ""} if g else None
    body.update(changes)
    return api("PUT", f"/apps/{app}", body, expect=expect)


def remove(*names):
    have = [a["name"] for a in api("GET", "/apps")]
    names = [n for n in names if n in have]
    if names:
        api("POST", "/apps/delete", {"names": names, "deleteVolumes": True})


def create(name, **kw):
    remove(name)
    return api("POST", "/apps", {"name": name, "projectId": "", "persistent": False, **kw})


def url(app, scheme="http"):
    return f"{scheme}://{app}.{ROOT}/"


def stage_auth():
    def anonymous():
        global TOKEN
        saved, TOKEN = TOKEN, ""
        api("GET", "/apps", expect=401)
        api("POST", "/auth/login", {"password": "wrong-password"}, expect=401)
        TOKEN = saved

    def otp():
        import hashlib, hmac, struct
        def code(secret, offset=0):
            mac = hmac.new(base64.b32decode(secret), struct.pack(">Q", int(time.time()) // 30 + offset), hashlib.sha1).digest()
            o = mac[-1] & 15
            return "%06d" % ((struct.unpack(">I", mac[o:o + 4])[0] & 0x7FFFFFFF) % 1000000)
        secret = api("POST", "/auth/otp/setup")["secret"]
        api("POST", "/auth/otp/enable", {"code": code(secret, -1)})
        try:
            assert api("POST", "/auth/login", {"password": PASSWORD}).get("otpRequired")
            assert api("POST", "/auth/login", {"password": PASSWORD, "otp": code(secret)}).get("token")
        finally:
            api("POST", "/auth/otp/disable", {"code": code(secret, 1)})

    check("anonymous and wrong password are refused", anonymous)
    check("two-factor login", otp)
    check("system info", lambda: api("GET", "/system")["rootDomain"] == ROOT)
    check("disk usage", lambda: api("GET", "/system/disk")["total"] > 0)


def stage_apps():
    def image():
        create("web")
        page(url("web"), "Waiting for the first deployment")
        deploy("web", "image", "nginx:1.29-alpine")
        page(url("web"), "Welcome to nginx")

    def dockerfile_and_rollback():
        deploy("web", "dockerfile", site("version-two"))
        page(url("web"), "version-two")
        api("POST", "/apps/web/rollback", {"version": 1})
        page(url("web"), "Welcome to nginx")
        api("POST", "/apps/web/rollback", {"version": 2})
        page(url("web"), "version-two")

    def definition():
        deploy("web", "definition", json.dumps({"schemaVersion": 2, "dockerfileLines": site("from-definition").splitlines()}))
        page(url("web"), "from-definition")

    def archive():
        v = upload("web", {"captain-definition": '{"schemaVersion":2,"dockerfilePath":"./docker/Dockerfile"}',
                           "docker/Dockerfile": "FROM nginx:1.29-alpine\nCOPY index.html /usr/share/nginx/html/\n",
                           "index.html": "from-tarball"})
        wait_build("web", v)
        page(url("web"), "from-tarball")

    def failed_build():
        res = deploy("web", "dockerfile", "FROM nginx:1.29-alpine\nRUN exit 3\n", want="failed")
        assert "exit" in res["log"]
        page(url("web"), "from-tarball")

    def env_logs_runtime():
        script = "FROM nginx:1.29-alpine\nARG GREETING\nRUN echo build-$GREETING > /usr/share/nginx/html/index.html\n" \
                 "CMD sh -c 'echo run-$GREETING; exec nginx -g \"daemon off;\"'\n"
        update("web", envVars=[{"key": "GREETING", "value": "hello"}], instanceCount=2)
        deploy("web", "dockerfile", script)
        page(url("web"), "build-hello")
        eventually(lambda: assert_(api("GET", "/apps/web/runtime")["running"] == 2))
        eventually(lambda: assert_("run-hello" in api("GET", "/apps/web/logs")["logs"]))

    def deploy_token():
        global TOKEN
        token = api("PUT", "/apps/web/token", {"enabled": True})["token"]
        saved, TOKEN = TOKEN, ""
        try:
            v = upload("web", {"Dockerfile": site("by-token")}, headers={"X-Sraakdock-App-Token": token})
            api("GET", "/apps", expect=401, headers={"X-Sraakdock-App-Token": token})
        finally:
            TOKEN = saved
        wait_build("web", v)
        page(url("web"), "by-token")

    def projects():
        p = api("POST", "/projects", {"id": "", "name": "e2e-" + uuid.uuid4().hex[:6], "parentId": "", "description": ""})
        update("web", projectId=p["id"], tags=["a", "b"])
        api("DELETE", f"/projects/{p['id']}", expect=409)
        update("web", projectId="")
        api("DELETE", f"/projects/{p['id']}")

    def persistent():
        create("data", persistent=True)
        deploy("data", "image", "nginx:1.29-alpine")
        update("data", volumes=[{"containerPath": "/usr/share/nginx/html", "volumeName": "e2e-html"}])
        page(url("data"), "Welcome to nginx")
        update("data", expect=400, instanceCount=2)

    def ports_and_override():
        create("ports")
        update("ports", ports=[{"containerPort": 80, "hostPort": 8088, "protocol": "tcp", "publishMode": "ingress"}],
               serviceOverride="TaskTemplate:\n  Resources:\n    Limits:\n      MemoryBytes: 134217728\n")
        deploy("ports", "image", "nginx:1.29-alpine")
        page(f"http://web.{ROOT}:8088/", "Welcome to nginx")

    def rename():
        create("oldname")
        deploy("oldname", "dockerfile", site("renamed"))
        remove("newname")
        api("POST", "/apps/oldname/rename", {"newName": "newname"})
        page(url("newname"), "renamed")

    def validation():
        api("POST", "/apps", {"name": "Bad_Name", "projectId": "", "persistent": False}, expect=400)
        api("POST", "/apps", {"name": "web", "projectId": "", "persistent": False}, expect=409)
        update("web", expect=400, serviceOverride="- not a mapping")

    check("deploy an image", image)
    check("deploy a Dockerfile and roll back", dockerfile_and_rollback)
    check("deploy a captain-definition", definition)
    check("deploy a tarball", archive)
    check("a failed build keeps the old version", failed_build)
    check("env vars, build args, instances, logs", env_logs_runtime)
    check("deploy token", deploy_token)
    check("projects and tags", projects)
    check("persistent volume", persistent)
    check("port mapping and service override", ports_and_override)
    check("rename", rename)
    check("validation", validation)


def assert_(ok):
    assert ok


def stage_http():
    custom = "custom." + ROOT

    def https():
        create("secure")
        deploy("secure", "dockerfile", site("over-tls"))
        api("POST", "/apps/secure/ssl", {"domain": ""})
        page(url("secure", "https"), "over-tls")
        update("secure", forceSsl=True)
        h = page(url("secure"), status=302)
        assert h["Location"] == url("secure", "https")

    def custom_domain():
        api("POST", "/apps/secure/domains", {"domain": custom})
        api("POST", "/apps/secure/ssl", {"domain": custom})
        page(f"https://{custom}/", "over-tls")
        api("POST", "/apps/web/domains", {"domain": custom}, expect=409)
        api("POST", "/apps/secure/domains", {"domain": "example.org"}, expect=400)

    def redirect():
        update("secure", redirectDomain=custom, redirectCode=301)
        h = page(f"https://secure.{ROOT}/x?y=1", status=301)
        assert h["Location"] == f"https://{custom}/x?y=1", h["Location"]
        update("secure", redirectDomain="")
        api("DELETE", f"/apps/secure/domains/{custom}")

    def basic_auth():
        update("secure", basicAuth={"user": "u", "password": "p4ssword"})
        page(url("secure", "https"), status=401)
        page(url("secure", "https"), "over-tls", headers={"Authorization": "Basic " + base64.b64encode(b"u:p4ssword").decode()})
        update("secure", basicAuth=None)
        page(url("secure", "https"), "over-tls")

    def bad_template():
        update("secure", expect=400, nginxTemplate="server { nonsense; }")
        assert api("GET", "/apps/secure")["nginxTemplate"] == ""
        page(url("secure", "https"), "over-tls")

    def custom_template():
        default = api("GET", "/system/nginx")["defaultApp"]
        update("secure", nginxTemplate=default.replace("location /.well-known/", "add_header X-Custom yes;\n    location /.well-known/"))
        eventually(lambda: assert_(fetch(url("secure", "https"), timeout=10)[2]["X-Custom"] == "yes"))
        update("secure", nginxTemplate="")

    def unknown_host():
        page(f"http://nothing-here.{ROOT}/", "Nothing here yet")

    check("app HTTPS and forced redirect", https)
    check("custom domain with HTTPS", custom_domain)
    check("domain redirect", redirect)
    check("basic auth", basic_auth)
    check("a broken nginx template is rejected", bad_template)
    check("a custom nginx template applies", custom_template)
    check("unknown hosts get the default page", unknown_host)


def stage_git():
    def run(app, repo, **secrets):
        create(app)
        update(app, git={"repo": repo, "branch": "main", "user": "", "password": "", "sshKey": "", **secrets})
        token = api("GET", f"/apps/{app}")["git"]["webhookToken"]
        hook = f"/webhooks/{app}?token={token}"
        assert "ignored" in api("POST", hook, {"ref": "refs/heads/other"})["status"]
        api("POST", f"/webhooks/{app}?token=nope", {"ref": "refs/heads/main"}, expect=401)
        b = api("POST", hook, {"ref": "refs/heads/main"})
        res = wait_build(app, b["version"])
        assert len(res["build"]["gitHash"]) == 40
        page(url(app), "from-git")

    if os.environ.get("SD_GIT_SSH"):
        key = open(os.environ["SD_GIT_KEY"]).read()
        check("git over SSH with webhook", lambda: run("gitssh", os.environ["SD_GIT_SSH"], sshKey=key))
    if os.environ.get("SD_GIT_HTTPS"):
        check("git over HTTP with password and webhook", lambda: run(
            "githttp", os.environ["SD_GIT_HTTPS"], user=os.environ["SD_GIT_USER"], password=os.environ["SD_GIT_PASSWORD"]))


def stage_cluster():
    host = os.environ["SD_NODE_HOST"]

    def registry():
        if not any(r["selfHosted"] for r in api("GET", "/registries")):
            api("POST", "/registries/self")
        eventually(lambda: page(f"https://registry.{ROOT}:996/v2/", status=401))
        create("pushed")
        deploy("pushed", "dockerfile", site("via-registry"))
        assert api("GET", "/apps/pushed/builds/1")["build"]["image"].startswith(f"registry.{ROOT}:996/")
        page(url("pushed"), "via-registry")

    def join():
        if not any(n["address"] == host for n in api("GET", "/nodes")):
            api("POST", "/nodes", {"host": host, "port": 22, "user": "root", "role": "worker",
                                   "privateKey": open(os.environ["SD_NODE_KEY"]).read()})
        eventually(lambda: assert_(len([n for n in api("GET", "/nodes") if n["state"] == "ready"]) == 2))

    def spread():
        worker = next(n["id"] for n in api("GET", "/nodes") if not n["current"])
        update("pushed", instanceCount=4)

        def both():
            tasks = api("GET", "/apps/pushed/runtime")["tasks"]
            running = {t["nodeId"] for t in tasks if t["state"] == "running" and t["desiredState"] == "running"}
            assert len(running) == 2, tasks[:4]
        eventually(both, 180)
        update("pushed", nodeId=worker, instanceCount=1)
        eventually(lambda: assert_(all(t["nodeId"] == worker for t in api("GET", "/apps/pushed/runtime")["tasks"]
                                       if t["state"] == "running")), 180)
        page(url("pushed"), "via-registry")
        update("pushed", nodeId="", instanceCount=2)

    check("self-hosted registry", registry)
    check("add a worker over SSH", join)
    check("replicas run on both servers", spread)


def stage_cleanup():
    check("unused images can be listed and deleted",
          lambda: api("POST", "/system/images/delete", {"ids": [i["id"] for i in api("GET", "/system/images?keepLast=1")], "keepLast": 1}))
    check("cleanup schedule", lambda: api("PUT", "/system/cleanup", {"enabled": True, "cron": "0 3 * * *", "keepLast": 2}))
    check("bad schedule is refused", lambda: api("PUT", "/system/cleanup", {"enabled": True, "cron": "x", "keepLast": 2}, expect=400))


def stage_teardown():
    check("delete the test apps", lambda: remove("web", "data", "ports", "newname", "secure", "gitssh", "githttp", "pushed"))


if __name__ == "__main__":
    TOKEN = api("POST", "/auth/login", {"password": PASSWORD})["token"]
    for stage in sys.argv[1:] or ["auth", "apps", "http", "cleanup"]:
        print(f"== {stage}", flush=True)
        globals()["stage_" + stage]()
    print(f"{len(FAILED)} failed" + (": " + ", ".join(FAILED) if FAILED else ""))
    sys.exit(1 if FAILED else 0)
