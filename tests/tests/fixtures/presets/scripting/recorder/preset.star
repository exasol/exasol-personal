load("@launcher", "deployment", "run")

# Commands run in the preset's copy, two levels below the deployment directory.
RECORD = "import sys; open('../../calls.txt', 'a').write(sys.argv[1] + '\\n')"
REFUSE = "import os, sys; sys.exit('prepare refused' if os.path.exists('../../refuse-prepare') else 0)"

def record(ctx, entry):
    run([ctx.vars["python"], "-c", RECORD, entry])

def init(ctx):
    record(ctx, "init greeting=" + ctx.vars["greeting"])

def prepare(ctx):
    run([ctx.vars["python"], "-c", REFUSE])
    record(ctx, "prepare")

def deploy(ctx):
    record(ctx, "deploy")
    deployment.set_node("n11", publicIp = "127.0.0.1", database = {"dbPort": "8563"})
    deployment.set_secrets(dbPassword = "unused")

def install(ctx):
    record(ctx, "install")

def start(ctx):
    record(ctx, "start")
