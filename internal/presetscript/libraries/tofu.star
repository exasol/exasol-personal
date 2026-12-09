# Lifecycle of a preset whose resources are an OpenTofu configuration in the
# preset directory. The configuration declares a `power_state` variable and
# the outputs `nodes`, mapping node names to their deployment details, and
# optionally `secrets`.

load("@launcher", "deployment", "tofu")

def deploy(ctx):
    values = dict(ctx.vars)
    values["deployment_id"] = ctx.deployment.id
    values["cluster_identity"] = ctx.deployment.cluster_identity
    values["deployment_created_at"] = ctx.deployment.created_at
    tofu.write_vars(values)
    tofu.init(update_lockfile = getattr(ctx, "update_lockfile", False))
    tofu.apply()
    publish()

def start(ctx):
    tofu.init()
    tofu.apply(vars = {"power_state": "running"})
    publish()

def stop(ctx):
    tofu.init()
    tofu.apply(vars = {"power_state": "stopped"})

def destroy(ctx):
    tofu.init()
    tofu.destroy()

# A started node can get a new address, so its details are published again.
def publish():
    outputs = tofu.outputs()
    for name, details in outputs.get("nodes", {}).items():
        deployment.set_node(name, **details)
    secrets = outputs.get("secrets")
    if secrets:
        deployment.set_secrets(**secrets)
