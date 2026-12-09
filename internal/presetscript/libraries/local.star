# Lifecycle of a preset that runs the database in the local runtime.

load("@launcher", "local")

def init(ctx):
    local.configure(ctx.vars)

def prepare(ctx):
    local.prepare(ctx.vars)

def deploy(ctx):
    local.deploy()

def start(ctx):
    local.configure(ctx.vars)
    local.start()

def stop(ctx):
    local.stop()

def destroy(ctx):
    local.destroy()
