use std::collections::HashMap;
use std::env;
use std::fs;
use std::io::ErrorKind;
use std::path::Path;

use axum::Router;
use axum::extract::State;
use axum::response::{Html, IntoResponse};
use axum::routing::get;
use minijinja::Environment;
use minijinja::value::Value;
use tower_http::services::ServeDir;

fn new_asset_url(public_dir: &str) -> impl Fn(&str) -> Value + Send + Sync + 'static {
    let base_url = env::var("APP_ASSET_URL")
        .unwrap_or_default()
        .trim_end_matches('/')
        .to_string();

    // Allow the manifest to not exist which is common in development.
    let manifest_path = Path::new(public_dir).join(".manifest.json");
    let manifest: HashMap<String, String> = match fs::read_to_string(manifest_path) {
        Ok(data) => serde_json::from_str(&data).expect("invalid .manifest.json"),
        Err(err) if err.kind() == ErrorKind::NotFound => HashMap::new(),
        Err(err) => panic!("failed to read .manifest.json: {err}"),
    };

    move |filename: &str| {
        let filename = filename.trim_start_matches('/');
        let digested = manifest.get(filename).map_or(filename, String::as_str);

        let url = if base_url.is_empty() {
            format!("/{digested}")
        } else {
            format!("{base_url}/{digested}")
        };

        Value::from_safe_string(url)
    }
}

async fn index(State(env): State<Environment<'static>>) -> impl IntoResponse {
    let tmpl = env.get_template("index.html").unwrap();

    Html(tmpl.render(()).unwrap())
}

#[tokio::main]
async fn main() {
    let public_dir = "public";

    let mut env = Environment::new();
    env.add_template(
        "index.html",
        r#"<link rel="stylesheet" href="{{ asset_url('css/app.css') }}">"#,
    )
    .unwrap();
    env.add_function("asset_url", new_asset_url(public_dir));

    let app = Router::new()
        .route("/", get(index))
        .with_state(env)
        .fallback_service(ServeDir::new(public_dir));

    let listener = tokio::net::TcpListener::bind("0.0.0.0:8000").await.unwrap();
    println!("Listening on http://{}", listener.local_addr().unwrap());
    axum::serve(listener, app).await.unwrap();
}
