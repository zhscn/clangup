import subprocess
import unittest
from pathlib import Path
from unittest import mock

from build import publish


class PublishTest(unittest.TestCase):
    def test_upload_presigns_one_object_at_a_time_and_recovers(self):
        descriptor = {
            "key": "releases/libcxx/23.1.7-1/targets/x/component.tar.zst",
            "size": 8,
            "sha256": "a" * 64,
            "content_type": "application/zstd",
            "cache_control": "public, max-age=31536000, immutable",
        }
        upload = {
            "schema": "clangup.upload-presign-response/v1",
            "objects": [
                {
                    "key": descriptor["key"],
                    "status": "upload",
                    "method": "PUT",
                    "url": "https://example.invalid/upload",
                    "headers": {"if-none-match": "*"},
                }
            ],
        }
        present = {
            "schema": "clangup.upload-presign-response/v1",
            "objects": [{"key": descriptor["key"], "status": "already_present"}],
        }
        with (
            mock.patch.object(publish, "request_json", side_effect=[upload, present]) as request,
            mock.patch.object(
                publish.subprocess,
                "run",
                return_value=subprocess.CompletedProcess([], 1),
            ) as run,
        ):
            publish.upload_object(
                "https://uploader.example",
                "token",
                descriptor,
                Path("component.tar.zst"),
            )

        self.assertEqual(request.call_count, 2)
        for call in request.call_args_list:
            self.assertEqual(call.args[2]["objects"], [descriptor])
        run.assert_called_once()


if __name__ == "__main__":
    unittest.main()
