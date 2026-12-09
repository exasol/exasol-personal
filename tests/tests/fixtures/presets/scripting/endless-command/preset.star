load("@launcher", "run")

# Touches a heartbeat file in the deployment directory until it is stopped.
HEARTBEAT = """
import pathlib, time
heartbeat = pathlib.Path('../../heartbeat')
while True:
    heartbeat.touch()
    time.sleep(0.1)
"""

def deploy(ctx):
    run([ctx.vars["python"], "-c", HEARTBEAT])
