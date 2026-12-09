load("@launcher", "deployment", "node")

def _access(ctx):
    if ctx.vars["mode"] == "unknown-kind":
        return {"kind": "telnet"}
    script = ctx.vars["access_script"]
    return {
        "kind": "command",
        "executable": ctx.vars["access_executable"],
        "shell": [script, "shell"],
        "exec": [script, "exec"],
        "execTty": [script, "exec-tty"],
    }

def deploy(ctx):
    deployment.set_secrets(dbPassword = "unused")
    mode = ctx.vars["mode"]
    details = {"database": {"dbPort": "8563"}}
    if mode != "no-host":
        details["publicIp"] = "127.0.0.1"
    if mode != "no-access":
        details["access"] = _access(ctx)
    deployment.set_node("n11", **details)
    if mode != "no-container":
        deployment.set_command("container", "n11", ["container-shell"], tty = True)

def install(ctx):
    if ctx.vars["mode"] == "full":
        node.exec("n11", ["install-step"])
