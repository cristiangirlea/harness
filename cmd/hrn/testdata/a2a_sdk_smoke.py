"""Read a synthetic run through the A2A 1.0.0 Python SDK."""
import asyncio
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import uuid

import httpx
from a2a import types
from a2a.client import A2ACardResolver, ClientConfig, ClientFactory


async def check(binary, home):
    run_id = uuid.uuid4().hex
    token = secrets.token_hex(32)
    record = home / "runs" / run_id
    record.mkdir(parents=True)
    (record / "task.json").write_text(json.dumps({"id": run_id}))
    env = dict(os.environ, HRN_HOME=str(home), HRN_A2A_TOKEN=token)
    server = subprocess.Popen(
        [binary, "a2a", "serve", run_id], stdout=subprocess.PIPE, text=True, env=env
    )
    try:
        base = server.stdout.readline().strip()
        assert base.startswith("http://127.0.0.1:")
        async with httpx.AsyncClient(trust_env=False, timeout=5) as http:
            card = await A2ACardResolver(http, base).get_agent_card()
            assert card.name == "HRN"
            assert card.supported_interfaces[0].url == base
            assert card.security_requirements[0].schemes["local"] is not None
            assert (await http.get(f"{base}/tasks/{run_id}")).status_code == 401
            http.headers["Authorization"] = "Bearer " + token
            client = ClientFactory(ClientConfig(
                httpx_client=http, streaming=False, supported_protocol_bindings=["HTTP+JSON"]
            )).create(card)
            request = types.GetTaskRequest(id=run_id, history_length=0)
            working = await client.get_task(request)
            assert working.status.state == types.TaskState.TASK_STATE_WORKING
            # A deterministic child stands in for an engine and never contacts a model.
            result = subprocess.run([sys.executable, "-I", "-c", "assert sum(range(5)) == 10"])
            (record / "result.json").write_text(json.dumps({
                "id": run_id, "result": {"status": "ok" if result.returncode == 0 else "error",
                                        "final": "PRIVATE_TEST_OUTPUT"}
            }))
            done = await client.get_task(request)
            assert done.id == run_id and done.status.state == types.TaskState.TASK_STATE_COMPLETED
            assert "PRIVATE_TEST_OUTPUT" not in str(done)
            assert (await http.get(f"{base}/tasks/other")).status_code == 404
            assert (await http.post(f"{base}/tasks/{run_id}:cancel")).status_code == 405
            print("SDK discovery OK; GetTask WORKING -> COMPLETED; anonymous=401 other=404 cancel=405")
    finally:
        server.terminate()
        server.wait(timeout=5)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as folder:
        asyncio.run(check(str(Path(sys.argv[1]).resolve()), Path(folder)))
