load("@launcher", "deployment", "files", "resource", "run")
load("@library//helpers.star", "greeting")

def deploy(ctx):
    files.write("greeting.txt", greeting())
    run([resource("tool")])
    deployment.set_node("n11", publicIp = "127.0.0.1", database = {"dbPort": "8563"})
    deployment.set_secrets(dbPassword = "unused")
