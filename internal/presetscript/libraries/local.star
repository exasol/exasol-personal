# Lifecycle of a preset that runs the database in the local runtime.

load("@launcher", "local")

def prepare(ctx):
    local.prepare()

def deploy(ctx):
    local.deploy()

def start(ctx):
    local.start()

def stop(ctx):
    local.stop()

def destroy(ctx):
    local.destroy()
