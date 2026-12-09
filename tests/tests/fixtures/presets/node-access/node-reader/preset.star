load("@launcher", "deployment")

def deploy(ctx):
    published = deployment.node("n11")
    deployment.set_node(
        "n12",
        publicIp = published["publicIp"],
        database = {"dbPort": published["database"]["dbPort"]},
    )
