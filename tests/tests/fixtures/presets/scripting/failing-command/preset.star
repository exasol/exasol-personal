load("@launcher", "run")

FAIL = "import sys; sys.stderr.write('the disk is full\\n'); sys.exit(3)"

def deploy(ctx):
    run([ctx.vars["python"], "-c", FAIL])
