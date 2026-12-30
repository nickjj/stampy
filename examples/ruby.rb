require "json"
require "rackup"
require "roda"

module AssetHelper
  PUBLIC_DIR = File.expand_path("public")
  ASSET_URL = ENV.fetch("APP_ASSET_URL", "").delete_suffix("/")

  # Allow the manifest to not exist which is common in development.
  MANIFEST = begin
    path = File.join(PUBLIC_DIR, ".manifest.json")
    File.exist?(path) ? JSON.parse(File.read(path)) : {}
  end

  def asset_url(filename)
    filename = filename.delete_prefix("/")
    digested = MANIFEST.fetch(filename, filename)

    ASSET_URL.empty? ? "/#{digested}" : "#{ASSET_URL}/#{digested}"
  end
end

class App < Roda
  plugin :public, root: AssetHelper::PUBLIC_DIR
  plugin :render

  include AssetHelper

  route do |r|
    r.public

    r.root do
      render(inline: <<~HTML)
        <link rel="stylesheet" href="<%= asset_url("css/app.css") %>">
      HTML
    end
  end
end

Rackup::Handler.default.run(App, Host: "0.0.0.0", Port: 8000)
