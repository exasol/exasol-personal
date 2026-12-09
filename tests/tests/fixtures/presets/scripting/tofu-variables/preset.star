load("@launcher", "deployment", "files", "tofu")

def deploy(ctx):
    tofu.write_vars(ctx.vars)
    tofu.init()
    tofu.apply()
    files.write("greeting.txt", tofu.outputs()["greeting"])
    deployment.set_node("n11", publicIp = "127.0.0.1", database = {"dbPort": "8563"})
    deployment.set_secrets(dbPassword = "unused")
