const fs = require('fs');
const path = require('path');
const express = require('express');

function createAssetUrl(publicDir) {
  const baseUrl = (process.env.APP_ASSET_URL || '').replace(/\/+$/, '');
  let manifest = {};

  // Allow the manifest to not exist which is common in development.
  try {
    const manifestPath = path.join(publicDir, '.manifest.json');
    manifest = JSON.parse(fs.readFileSync(manifestPath));
  } catch (err) {
    if (err.code !== 'ENOENT') throw err;
  }

  return (filename) => {
    const normalizedName = filename.replace(/^\/+/, '');
    const digested = manifest[normalizedName] || normalizedName;

    return baseUrl ? `${baseUrl}/${digested}` : `/${digested}`;
  };
}

const app = express();
const publicDir = path.resolve('public');

app.locals.assetUrl = createAssetUrl(publicDir);
app.use(express.static(publicDir));

app.get('/', (req, res) => {
  res.send(`<link rel="stylesheet" href="${req.app.locals.assetUrl('css/app.css')}">\n`);
});

const host = '0.0.0.0';
const port = 8000;

app.listen(port, host, () => {
  console.log(`Listening on http://${host}:${port}`);
});
