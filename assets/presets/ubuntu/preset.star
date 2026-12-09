load("@launcher", "deployment", "files", "json", "log", "node")

INSTALL_LOG = [
    log.match("EXASOL-INSTALL-STEP: (.+)", "$1"),
    log.match("EXASOL-INSTALL-SUBSTEP: (.+)", "  $1"),
    log.match("EXASOL-INSTALL-ERROR: (.+)", "$1", level = "error"),
    log.match("(Exasol version: .+)", "  C4: $1"),
    log.match("(Exasol package: .+)", "  C4: $1"),
    log.match("(Fetching Exasol packages)", "  C4: $1. This may take a few minutes."),
    log.match("(Copying Exasol packages to remote hosts)", "  C4: $1. This may take a few minutes."),
    log.match("(Extracting packages)", "  C4: $1. This may take a few minutes."),
]

def init(ctx):
    values = dict(ctx.vars)
    values["deployment_id"] = ctx.deployment.id
    values["cluster_identity"] = ctx.deployment.cluster_identity
    values["version_check_url"] = ctx.deployment.version_check_url
    files.write("files/root/etc/exasol_launcher/installation.json", json.encode(values))

def deploy(ctx):
    deployment.set_command(
        "container",
        "n11",
        ["/usr/bin/env", "bash", "/opt/exasol_launcher/scripts/connectCos.sh"],
        tty = True,
    )

def install(ctx):
    node.exec("n11", file = "monitor-installation.sh", log = INSTALL_LOG)
