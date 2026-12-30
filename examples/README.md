# Examples

## 🔌 Backend Integrations

These examples demonstrate how to integrate Stampy with different tech stacks.
For Stampy CLI usage and configuration examples please check out the [main
README](../README.md).

All examples are fully working web servers that tie together everything. You
can copy / paste what you need from any of the examples in this directory.

## Using Them

At the end of the day, your application will need a template helper so you can
reference names like `css/app.css` or `images/logo.png` which maps back to the
digested filename that changes depending on the contents of the file.

Rather than try to include examples for every language + web framework combo
I've either used the standard library for a language or picked a framework
that's popular in that language.

This works out nicely because even if you don't use the same web framework in
that example it all works out because the template helper function is 100% the
same in that language. You can copy / paste it.

The only framework or template engine specific difference is how it registers a
global template function so you can use it in all of your views such as `{{
assetURL "css/app.css" }}`.

In all cases, that's typically a 1 liner that assigns the custom function to
whatever framework or template engine you're using. If you're not sure, you can
Google for "how do I register a global template function in XYZ so I can access
it in any template?" where "XYZ" is your framework or template engine of
choice.

The real takeaway here is Stampy doesn't require anything crazy or special to
work. It's literally 1 function that reads the manifest file and being able to
run that function in your templates.

## How It Works

All of the examples share these traits for the template helper function:

- Use `assetURL` for the template global function using whatever casing makes sense for that language
- Open the manifest JSON file but allow the file not to exist which is common in development
- Ensure reading the manifest file only happens once on app boot so it's not read on every request
- Ensure asset lookups are lightning fast `O(1)` using an in-memory dictionary lookup
- Optionally support reading `APP_ASSET_URL` from an environment variable so you can serve your assets through a CDN, if this value is undefined or empty it defaults to an empty string

Each example also has a single route set up showing how to use the template
helper function.

Lastly, if you're copy / pasting, all examples have this idea of a public
directory path. The examples are set up where a `public/` directory exists
adjacent to the main application. If your app is in its own subdirectory
(`hello/app.py`), you can modify the public directory from `public` to
`../public` which is fairly common. For example, I use `../public` in both my
[docker-flask-example](https://github.com/nickjj/docker-flask-example) and
[docker-node-example](https://github.com/nickjj/docker-node-example) starter
apps.

## Running Them

It's not necessary to run them, but tests exists to confirm each example is in
working order.

If you clone this repo you can run any of them through Docker with `./run
test:example python.py` (replace `python.py` with the one you want to run). It
starts up the app, runs a few curl commands to show you the rendered template
and confirms the template helper looked up a digested asset correctly.

You can also run `./run test:example:all` to run all of them in parallel. This
runs in a weekly CI schedule to help ensure things are always working.
