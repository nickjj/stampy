import json
import os
from pathlib import Path

from flask import Flask, render_template_string, url_for


# This is named static_url_for instead of asset_url because Flask already has
# url_for and instead of monkey patching it we can extend it with new behavior.
def register_static_url_for(app):
    if not app.static_folder:
        return

    asset_url = os.getenv("APP_ASSET_URL", "").rstrip("/")
    manifest = {}

    # Allow the manifest to not exist which is common in development.
    try:
        manifest_path = Path(app.static_folder) / ".manifest.json"
        manifest = json.loads(manifest_path.read_bytes())
    except FileNotFoundError:
        pass

    def static_url_for(endpoint, **values):
        filename = values["filename"].lstrip("/")
        values["filename"] = manifest.get(filename, filename)
        url = url_for(endpoint, **values)

        return f"{asset_url}/{url.lstrip('/')}" if asset_url else url

    app.add_template_global(static_url_for)


def create_app():
    app = Flask(__name__, static_folder="public", static_url_path="")

    register_static_url_for(app)

    @app.get("/")
    def index():
        return render_template_string(
            """
                <link rel="stylesheet" href="{{ static_url_for('static', filename='css/app.css') }}">
            """.strip()
        )

    return app
