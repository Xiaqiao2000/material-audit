"""Start and stop an isolated single-worker process with the supplied test database."""
import json
import os
import secrets
import shutil
import socket
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch
import uuid
from pathlib import Path
from test_workflow import call, login, make_user, upload, wait


class Restart(unittest.TestCase):
    def test_running_interrupts_and_queued_continues(self):
        binary = os.environ.get("AUDIT_RESTART_BINARY")
        dsn = os.environ.get("AUDIT_RESTART_DSN")
        if not binary or not dsn:
            self.skipTest("provide a dedicated empty database and built server")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        root = Path(__file__).resolve().parents[1]
        with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ):
            admin_pw = secrets.token_urlsafe(20)
            env = dict(os.environ, AUDIT_LISTEN="127.0.0.1:"+str(port),AUDIT_MYSQL_DSN=dsn,AUDIT_MASTER_KEY=secrets.token_hex(32),AUDIT_STORAGE=tmp,AUDIT_LOG_DIR=str(Path(tmp)/"logs"),AUDIT_ADMIN_PASSWORD=admin_pw,AUDIT_WORKERS="1",AUDIT_PARSER=str(root/"parser-py/parser_cli.py"))
            os.environ["AUDIT_TEST_URL"]="http://127.0.0.1:"+str(port)
            def start():
                proc = subprocess.Popen([binary],env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
                for _ in range(100):
                    if proc.poll() is not None:
                        self.fail("isolated server exited during startup")
                    try:
                        call("GET","/health")
                        break
                    except OSError:
                        time.sleep(.06)
                return proc
            p=start()
            try:
                admin=login("admin",admin_pw)
                _,token,_=make_user(admin)
                model=call("POST","/models",token,dict(name="slow",base_url=os.getenv("AUDIT_TEST_GATEWAY", "http://127.0.0.1:18562/v1"),model_id="slow-fixture",max_concurrency=1))
                f=upload(token,"startup.txt","项目巡检交付记录。".encode())
                files=wait(token,"/records/"+f["operation_id"])["material_ids"]
                payload=dict(material_ids=files,model_id=model["id"])
                running=call("POST","/audits",token,payload,uuid.uuid4().hex,202)["audit_id"]
                for _ in range(150):
                    if call("GET","/audits/"+running+"/progress",token)["status"]=="running":
                        break
                    time.sleep(.02)
                queued=call("POST","/audits",token,payload,uuid.uuid4().hex,202)["audit_id"]
                self.assertEqual("queued",call("GET","/audits/"+queued+"/progress",token)["status"])
                p.terminate()
                p.wait(timeout=12)
                p=start()
                self.assertEqual("interrupted",call("GET","/audits/"+running+"/progress",token)["status"])
                stopped=call("GET","/audits/"+running,token)
                self.assertEqual(len(stopped["points"]),len(stopped["results"]))
                self.assertTrue(any(r["method"]=="unverified" and r["diagnostic_code"]=="interrupted" for r in stopped["results"]))
                self.assertTrue(stopped["can_resume_in_place"])
                self.assertEqual(len(stopped["resume_attempts"]), 1)
                done=wait(token,"/audits/"+queued+"/progress")
                self.assertEqual("completed",done["status"])
                origin = "/audits/" + running
                resumed = call("POST", origin + "/resume", token, {}, uuid.uuid4().hex, 202)
                child = "/audits/" + resumed["audit_id"]
                self.assertEqual("completed", wait(token, child + "/progress")["status"])
                original = call("GET", origin, token)
                self.assertEqual(original["status"], "interrupted")
                self.assertEqual(original["results"], stopped["results"])
                self.assertFalse(original["can_resume_in_place"])
                self.assertEqual(original["current_attempt_id"], resumed["audit_id"])
            finally:
                if p.poll() is None:
                    p.terminate()
                    p.wait(timeout=12)


if __name__ == "__main__":
    unittest.main(verbosity=2)

