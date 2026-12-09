load("@launcher", "deployment", "host", "log", "run")

# Commands run in the preset's copy, two levels below the deployment directory.
ARGUMENTS = "import json, sys; open('../../arguments.json', 'w').write(json.dumps(sys.argv[1:]))"
CREDENTIAL = "import os; open('../../credential.txt', 'w').write(os.environ.get('IONOS_TOKEN', ''))"
PROGRESS = "import sys; sys.stdout.buffer.write(b'STEP: Installing\\nSTEP: Configuring\\r\\nALERT: disk almost full\\n')"

PROGRESS_LOG = [
    log.match("STEP: (.+)", "$1"),
    log.match("ALERT: (.+)", "$1", level = "error"),
]

def deploy(ctx):
    python = ctx.vars["python"]
    run([python, "-c", ARGUMENTS, "two words", "plain"])
    run([python, "-c", CREDENTIAL])
    run([python, "-c", PROGRESS], log = PROGRESS_LOG)
    if host.os == "windows":
        run("echo %OS%> ..\\..\\shell.txt", shell = True)
    deployment.set_node("n11", publicIp = "127.0.0.1", database = {"dbPort": "8563"})
    deployment.set_secrets(dbPassword = "unused")
