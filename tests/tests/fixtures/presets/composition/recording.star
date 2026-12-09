# Records every lifecycle function it runs, so tests can check the order
# presets run in. A copied preset runs from its own directory, which is named
# after the preset.
load("@launcher", "deployment", "files", "run")

def _record(entry):
    run(["sh", "-c", 'echo "$(basename "$PWD") $1" >> "$COMPOSITION_LOG"', "record", entry])

def init(ctx):
    _record("init")
    if "message" in ctx.vars:
        files.write("files/root/etc/motd", ctx.vars["message"])

def prepare(ctx):
    _record("prepare")

def deploy(ctx):
    _record("deploy")
    if "version" in ctx.vars:
        _record("version=" + ctx.vars["version"])
    run(["sh", "-c", '[ ! -f ../../files/root/etc/motd ] || echo "$(basename "$PWD") sees $(cat ../../files/root/etc/motd)" >> "$COMPOSITION_LOG"'])

    # Any node with command access lets the launcher finish a deployment
    # without a database, and records what a later preset runs on the node.
    deployment.set_node(
        "n11",
        publicIp = "127.0.0.1",
        database = {"dbPort": "8563"},
        access = {
            "kind": "command",
            "executable": "/bin/sh",
            "exec": ["-c", 'cat > /dev/null; echo "node $*" >> "$COMPOSITION_LOG"', "node"],
        },
    )
    deployment.set_secrets(dbPassword = "unused")

def install(ctx):
    _record("install")

def start(ctx):
    _record("start")

def stop(ctx):
    _record("stop")

def destroy(ctx):
    _record("destroy")
