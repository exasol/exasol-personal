load("@launcher", "deployment", "files", "json", "run")

PARTIAL = "import sys; sys.stdout.write('partial result'); sys.exit(4)"

def deploy(ctx):
    result = run([ctx.vars["python"], "-c", PARTIAL], check = False)
    files.write("result.json", json.encode({"code": result.code, "stdout": result.stdout}))
    deployment.set_node("n11", publicIp = "127.0.0.1", database = {"dbPort": "8563"})
    deployment.set_secrets(dbPassword = "unused")
