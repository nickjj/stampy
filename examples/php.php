<?php

declare(strict_types=1);

// Adjust $publicDir if your app lives in a subdirectory (e.g., __DIR__ . '/../public').
$publicDir = __DIR__ . '/public';

// Serve static files directly from $publicDir when using PHP's built-in server.
if (PHP_SAPI === 'cli-server') {
    $path = parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
    $file = $publicDir . $path;

    if ($path !== '/' && is_file($file)) {
        header('Content-Type: text/css; charset=utf-8');
        readfile($file);
        exit;
    }
}

require __DIR__ . '/vendor/autoload.php';

use Psr\Http\Message\ResponseInterface as Response;
use Psr\Http\Message\ServerRequestInterface as Request;
use Slim\Factory\AppFactory;
use Slim\Views\Twig;
use Slim\Views\TwigMiddleware;
use Twig\TwigFunction;

function registerAssetUrl(Twig $twig, string $publicDir): void
{
    $assetUrl = rtrim(getenv('APP_ASSET_URL') ?: '', '/');
    $manifest = [];

    // Allow the manifest to not exist which is common in development.
    $manifestPath = $publicDir . '/.manifest.json';
    if (is_file($manifestPath)) {
        $manifest = json_decode(file_get_contents($manifestPath), true) ?? [];
    }

    $assetUrlFn = static function (string $path) use ($manifest, $assetUrl): string {
        $filename = ltrim($path, '/');
        $resolved = $manifest[$filename] ?? $filename;

        return $assetUrl !== '' ? "{$assetUrl}/{$resolved}" : "/{$resolved}";
    };

    $twig->getEnvironment()->addFunction(new TwigFunction('asset_url', $assetUrlFn));
}

$app = AppFactory::create();
$app->setBasePath('');

$twig = Twig::create(__DIR__, ['cache' => false]);
registerAssetUrl($twig, $publicDir);

$app->add(TwigMiddleware::create($app, $twig));

$app->get('/', function (Request $request, Response $response) use ($twig): Response {
    $template = <<<'HTML'
        <link rel="stylesheet" href="{{ asset_url('css/app.css') }}">
        HTML;

    $html = $twig->getEnvironment()
        ->createTemplate($template . "\n")
        ->render();

    $response->getBody()->write($html);

    return $response;
});

$app->run();
