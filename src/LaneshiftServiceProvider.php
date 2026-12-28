<?php

namespace Laneshift;

use Illuminate\Foundation\Http\Middleware\PreventRequestsDuringMaintenance;
use Illuminate\Support\ServiceProvider;
use Laneshift\Commands\CacheForgetCommand;
use Laneshift\Commands\CanaryCommand;
use Laneshift\Commands\DevCommand;
use Laneshift\Commands\TopCommand;
use Laneshift\Commands\DoctorCommand;
use Laneshift\Commands\ExportConfigCommand;
use Laneshift\Commands\InstallCommand;
use Laneshift\Commands\ComposeCommand;
use Laneshift\Commands\FlagsCommand;
use Laneshift\Commands\MakeLaneCommand;
use Laneshift\Commands\MiddlewareCommand;
use Laneshift\Commands\ModelsCommand;
use Laneshift\Commands\ProxyCommand;
use Laneshift\Commands\ShadowReportCommand;
use Laneshift\Commands\ContractsGenerateCommand;
use Laneshift\Commands\ContractsDiffCommand;
use Laneshift\Commands\ContractsTestCommand;
use Laneshift\Commands\RoutesCommand;
use Laneshift\Commands\SuggestCommand;

class LaneshiftServiceProvider extends ServiceProvider
{
    public function register(): void
    {
        $this->mergeConfigFrom(__DIR__.'/../config/laneshift.php', 'laneshift');
        $this->app->singleton(Flags::class, fn ($app) => new Flags($app['cache']->store($app['config']->get('laneshift.flags.store'))));
        // not a singleton: #[Lane] attributes are read from the router as it is when the map is asked for (§31A)
        $this->app->bind(RouteMap::class, fn () => RouteMap::fromConfig());
    }

    public function boot(): void
    {
        if ($this->app['config']->get('laneshift.contracts.serve')) {
            try {
                // ponytail: reflects the contract classes on every boot; cache the model (or route:cache the closures away) when that shows up in a profile
                Contracts\Registrar::register($this->app['config']->get('laneshift'));
            } catch (\InvalidArgumentException $e) {
                report($e); // a broken contract must not take the whole app down; laneshift:contracts:generate/doctor print it
            }
        }
        if ($this->app['config']->get('laneshift.health_route', true)) {
            $this->healthRoute();
        }
        if (! $this->app->runningInConsole()) {
            return;
        }
        $this->publishes([__DIR__.'/../config/laneshift.php' => config_path('laneshift.php')], 'laneshift-config');
        $this->commands([
            InstallCommand::class, \Laneshift\Commands\AddCommand::class, ExportConfigCommand::class, DevCommand::class, ModelsCommand::class,
            DoctorCommand::class, ProxyCommand::class, ShadowReportCommand::class,
            MakeLaneCommand::class, SuggestCommand::class, FlagsCommand::class, ComposeCommand::class,
            CanaryCommand::class, CacheForgetCommand::class, TopCommand::class, RoutesCommand::class, MiddlewareCommand::class, ContractsGenerateCommand::class, ContractsDiffCommand::class, ContractsTestCommand::class, \Laneshift\Commands\FallbackCommand::class,
            \Laneshift\Commands\RetireCommand::class,
        ]);
    }

    /** The PHP lane's health check, same shape as the lanes'. A route the app defines itself replaces it. */
    private function healthRoute(): void
    {
        // lanes answer health while the app is down, so PHP does too
        PreventRequestsDuringMaintenance::except(Maintenance::HEALTH);
        if (! $this->app->routesAreCached()) {
            $this->app['router']->get(Maintenance::HEALTH, fn () => ['ok' => true, 'lane' => 'php', 'maintenance' => Maintenance::payload() !== null]);
        }
    }
}
