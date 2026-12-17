<?php

namespace Laneshift\Proxy;

use InvalidArgumentException;
use Laneshift\Attributes\Routes;
use Laneshift\AuthPins;
use Laneshift\Livewire;
use Laneshift\RouteMap;

/**
 * Static-proxy snippets equivalent to the route map (for people not using laneshift-proxy). Auth paths (AuthPins),
 * Livewire routes and #[PinnedToPhp] actions stay on PHP; other pins are laneshift-proxy only.
 *
 * Forwarded and laneshift headers are always overwritten or removed: a client cannot set them. `$httpsHosts` are host
 * names that a TLS front serves, where the lanes must be told `X-Forwarded-Proto: https`.
 */
class Generator
{
    public const FILES = ['caddy' => 'Caddyfile', 'nginx' => 'laneshift.nginx.conf', 'traefik' => 'laneshift.traefik.yml', 'apache' => 'laneshift.apache.conf'];

    /** Request headers only a proxy may set; the lane header and request id are set (or removed) separately. */
    private const STRIP = ['Forwarded', 'X-Forwarded-Port', 'X-Forwarded-Prefix', 'X-Real-Ip', 'X-Laneshift-Force-Lane', 'X-Laneshift-Trace-Id'];

    /**
     * `X_Forwarded_For`, `X-Forwarded_For`, ...: PHP reads each as the dashed header. nginx and Caddy drop underscore
     * names themselves; Traefik and Apache forward them and can only remove exact names, so spell out every mix.
     */
    private static function underscored(): array
    {
        $out = [];
        foreach ([...self::STRIP, 'X-Forwarded-For', 'X-Forwarded-Host', 'X-Forwarded-Proto', 'X-Laneshift-Lane', 'X-Laneshift-Request-Id'] as $name) {
            $mixes = [''];
            foreach (explode('-', $name) as $i => $part) {
                $mixes = $i === 0 ? [$part] : array_merge(...array_map(fn ($m) => ["$m-$part", "{$m}_$part"], $mixes));
            }
            array_push($out, ...array_filter($mixes, fn ($m) => str_contains($m, '_')));
        }

        return $out;
    }

    public static function generate(string $target, RouteMap $map, string $listen, array $httpsHosts = []): string
    {
        // published configs explode on "," without trimming
        $httpsHosts = array_values(array_filter(array_map('trim', $httpsHosts), 'strlen'));
        foreach ($httpsHosts as $h) {
            if (! preg_match('/^[A-Za-z0-9.-]+$/D', $h)) {
                throw new InvalidArgumentException("Invalid host name '$h'");
            }
        }
        // first match wins: #[PinnedToPhp] goes in front of every lane rule
        $pins = array_map(fn ($p) => ['lane' => 'php'] + $p, [...Livewire::pins(), ...Routes::pins()]);
        $map = new RouteMap(['routes' => [...$pins, ...$map->routes()]] + $map->config);

        return match ($target) {
            'caddy' => self::caddy($map, $listen, $httpsHosts),
            'nginx' => self::nginx($map, $listen, $httpsHosts),
            'traefik' => self::traefik($map, $httpsHosts),
            'apache' => self::apache($map, $listen, $httpsHosts),
            default => throw new InvalidArgumentException("Unknown target '$target' (".implode('|', array_keys(self::FILES)).')'),
        };
    }

    /** The route map as the rules see it: a GET route also answers HEAD, as in Laravel. */
    private static function routes(RouteMap $map): array
    {
        return array_map(fn ($r) => empty($r['methods']) ? $r : ['methods' => RouteMap::withHead($r['methods'])] + $r, $map->routes());
    }

    private static function hostport(string $url): string
    {
        return parse_url($url, PHP_URL_HOST).':'.(parse_url($url, PHP_URL_PORT) ?: (parse_url($url, PHP_URL_SCHEME) === 'https' ? 443 : 80));
    }

    /**
     * Lanes marked `read_only_session`, whose cookies must not reach the browser. laneshift-proxy drops only the
     * session and XSRF-TOKEN cookies; stock nginx and Traefik cannot pick one, so every rule here drops them all.
     */
    private static function readOnly(RouteMap $map): array
    {
        return array_keys(array_filter($map->lanes(), fn ($l) => ! empty($l['read_only_session'])));
    }

    /** Lane name => url, the app itself included as `php`. */
    private static function upstreams(RouteMap $map): array
    {
        return array_map(fn ($l) => $l['url'], $map->lanes()) + ['php' => $map->phpUrl()];
    }

    public static function caddy(RouteMap $map, string $listen, array $httpsHosts = []): string
    {
        $up = self::upstreams($map);
        $readOnly = self::readOnly($map);
        $proxy = function (string $lane) use ($up, $httpsHosts, $readOnly) {
            $o = "\t\t\treverse_proxy ".self::hostport($up[$lane])." {\n"
                ."\t\t\t\theader_up X-Laneshift-Lane $lane\n\t\t\t\theader_up X-Laneshift-Request-Id {http.request.uuid}\n";
            foreach (self::STRIP as $h) {
                $o .= "\t\t\t\theader_up -$h\n";
            }
            $o .= $httpsHosts ? "\t\t\t\theader_up X-Forwarded-Proto {laneshift_proto}\n" : '';

            $o .= in_array($lane, $readOnly, true) ? "\t\t\t\theader_down -Set-Cookie\n" : '';

            return $o."\t\t\t\theader_down X-Laneshift-Lane $lane\n\t\t\t\theader_down -X-Laneshift-Cache-Tags\n\t\t\t}\n";
        };
        $out = "# generated by laneshift:proxy - do not edit\n:".self::port($listen)." {\n".(self::host($listen) ? "\tbind ".self::host($listen)."\n" : '');
        if ($httpsHosts) {
            $out .= "\tmap {host} {laneshift_proto} {\n".implode('', array_map(fn ($h) => "\t\t$h https\n", $httpsHosts))."\t\tdefault {scheme}\n\t}\n";
        }
        // `route` keeps the written order: outside it Caddy re-sorts handle blocks by path
        $out .= "\troute {\n";
        foreach (self::routes($map) as $i => $r) {
            $m = ! empty($r['methods']) ? "\n\t\t\tmethod ".implode(' ', array_map('strtoupper', $r['methods'])) : '';
            $auth = $r['lane'] === 'php' ? '' : "\n\t\t\tnot path_regexp `(?is)^".AuthPins::regex().'$`';
            // a regex, not `path`: that matcher ignores case and its `*` stops at `/`
            $path = '(?s)^'.str_replace('\*', '.*', preg_quote($r['path'])).'$';
            $out .= "\t\t@lane$i {\n\t\t\tpath_regexp `$path`$m$auth\n\t\t}\n\t\thandle @lane$i {\n".$proxy($r['lane'])."\t\t}\n";
        }

        return $out."\t\thandle {\n".$proxy('php')."\t\t}\n\t}\n}\n";
    }

    public static function nginx(RouteMap $map, string $listen, array $httpsHosts = []): string
    {
        $out = "# generated by laneshift:proxy - include inside http { }\n";
        foreach (self::upstreams($map) as $name => $url) {
            $out .= "upstream laneshift_$name { server ".self::hostport($url)."; }\n";
        }
        $out .= "map \"\$request_method:\$uri\" \$laneshift_lane {\n\tdefault php;\n";
        // first match wins, so auth comes before every lane rule
        $out .= "\t\"~*(?s)^[A-Z]+:".addcslashes(AuthPins::regex(), '"')."\$\" php;\n";
        foreach (self::routes($map) as $r) {
            $meth = ! empty($r['methods']) ? '('.implode('|', array_map('strtoupper', $r['methods'])).')' : '[A-Z]+';
            $out .= "\t\"~(?s)^$meth:".addcslashes(str_replace('\*', '.*', preg_quote($r['path'])), '"')."\$\" {$r['lane']};\n";
        }
        $out .= "}\nmap \$http_upgrade \$laneshift_connection {\n\tdefault upgrade;\n\t\"\" \"\";\n}\n";
        if ($httpsHosts) {
            $out .= "map \$host \$laneshift_proto {\n\tdefault \$scheme;\n".implode('', array_map(fn ($h) => "\t\"$h\" https;\n", $httpsHosts))."}\n";
        }
        $set = [
            'Host' => '$http_host', 'X-Forwarded-For' => '$remote_addr', 'X-Forwarded-Proto' => $httpsHosts ? '$laneshift_proto' : '$scheme',
            'X-Forwarded-Host' => '$http_host', 'X-Laneshift-Lane' => '$laneshift_lane', 'X-Laneshift-Request-Id' => '$request_id',
            'Upgrade' => '$http_upgrade', 'Connection' => '$laneshift_connection',
        ] + array_fill_keys(self::STRIP, '""');
        $proxy = '';
        foreach ($set as $k => $v) {
            $proxy .= "\t\tproxy_set_header $k $v;\n";
        }
        $proxy .= "\t\tproxy_http_version 1.1;\n\t\tproxy_buffering off;\n"
            ."\t\tproxy_hide_header X-Laneshift-Lane;\n\t\tproxy_hide_header X-Laneshift-Cache-Tags;\n"
            ."\t\tadd_header X-Laneshift-Lane \$laneshift_lane always;\n"
            ."\t\tproxy_pass http://laneshift_\$laneshift_lane;\n";
        // proxy_hide_header cannot be conditional, so a read-only lane gets a location of its own: 418 jumps to it
        $jump = $own = '';
        if ($readOnly = self::readOnly($map)) {
            $out .= "map \$laneshift_lane \$laneshift_read_only {\n\tdefault 0;\n".implode('', array_map(fn ($l) => "\t$l 1;\n", $readOnly))."}\n";
            $jump = "\t\terror_page 418 = @laneshift_read_only;\n\t\tif (\$laneshift_read_only) {\n\t\t\treturn 418;\n\t\t}\n";
            $own = "\tlocation @laneshift_read_only {\n\t\tproxy_hide_header Set-Cookie;\n$proxy\t}\n";
        }

        return $out."server {\n\tlisten ".self::address($listen).";\n\tclient_max_body_size 0;\n\tlocation / {\n$jump$proxy\t}\n$own}\n";
    }

    public static function traefik(RouteMap $map, array $httpsHosts = []): string
    {
        $routers = $services = $middlewares = '';
        $n = count($map->routes()) + 1;
        $host = implode(' || ', array_map(fn ($h) => "Host(`$h`)", $httpsHosts));
        $router = function (string $name, string $rule, int $priority, string $lane) use ($n, $host) {
            // single quotes: the regexes hold backslashes, which a double-quoted YAML string rejects
            $yaml = fn (string $name, string $rule, int $priority, string $mw) => "    $name:\n      rule: '".str_replace("'", "''", $rule)."'\n"
                ."      priority: $priority\n      service: $lane\n      middlewares: [$mw]\n";
            $o = $yaml($name, $rule, $priority, "lane-$lane");

            // the same router again for the hosts behind TLS, above every plain one
            return $host === '' ? $o : $o.$yaml("$name-https", "($host) && $rule", $priority + $n + 1, "lane-$lane, https");
        };
        foreach (self::routes($map) as $i => $r) {
            $rule = 'PathRegexp(`(?s)^'.str_replace('\\*', '.*', preg_quote($r['path'])).'$`)';
            if (! empty($r['methods'])) {
                $rule .= ' && ('.implode(' || ', array_map(fn ($m) => 'Method(`'.strtoupper($m).'`)', $r['methods'])).')';
            }
            if ($r['lane'] !== 'php') {
                $rule .= ' && !PathRegexp(`(?is)^'.AuthPins::regex().'$`)';
            }
            $routers .= $router("lane$i", $rule, $n - $i + 1, $r['lane']);
        }
        $routers .= $router('php', 'PathPrefix(`/`)', 1, 'php');
        $readOnly = self::readOnly($map);
        foreach (self::upstreams($map) as $name => $url) {
            $services .="    $name:\n      loadBalancer:\n        servers:\n          - url: \"$url\"\n";
            // an empty value removes the header
            $middlewares .= "    lane-$name:\n      headers:\n        customRequestHeaders:\n          X-Laneshift-Lane: \"$name\"\n"
                ."          X-Laneshift-Request-Id: \"\"\n".implode('', array_map(fn ($h) => "          $h: \"\"\n", [...self::STRIP, ...self::underscored()]))
                ."        customResponseHeaders:\n          X-Laneshift-Lane: \"$name\"\n          X-Laneshift-Cache-Tags: \"\"\n"
                .(in_array($name, $readOnly, true) ? "          Set-Cookie: \"\"\n" : '');
        }
        if ($host !== '') {
            $middlewares .= "    https:\n      headers:\n        customRequestHeaders:\n          X-Forwarded-Proto: \"https\"\n";
        }

        return "# generated by laneshift:proxy - Traefik v3 file provider\nhttp:\n  routers:\n$routers  services:\n$services  middlewares:\n$middlewares";
    }

    public static function apache(RouteMap $map, string $listen, array $httpsHosts = []): string
    {
        $up = array_map(fn ($url) => 'http://'.self::hostport($url), self::upstreams($map));
        $port = self::port($listen);
        $out = "# generated by laneshift:proxy - include at server level (httpd 2.4.47+)\n"
            ."# needs mod_proxy, mod_proxy_http, mod_headers, mod_rewrite, mod_unique_id\nListen ".self::address($listen)."\n";
        foreach (array_unique($up) as $url) {
            $out .= "<Proxy \"$url\">\n\tProxySet upgrade=websocket\n</Proxy>\n";
        }
        $out .= "<VirtualHost *:$port>\n\tProxyPreserveHost On\n\tProxyAddHeaders Off\n\tAllowEncodedSlashes NoDecode\n";
        foreach ([...self::STRIP, ...self::underscored()] as $h) {
            $out .= "\tRequestHeader unset $h early\n";
        }
        $out .= "\tRequestHeader set X-Forwarded-For \"expr=%{REMOTE_ADDR}\"\n\tRequestHeader set X-Forwarded-Host \"expr=%{HTTP_HOST}\"\n"
            ."\tRequestHeader set X-Forwarded-Proto \"expr=%{REQUEST_SCHEME}\"\n";
        foreach ($httpsHosts as $h) {
            // HTTP_HOST keeps the port and the client's case; the other three targets match the bare name
            $out .= "\tRequestHeader set X-Forwarded-Proto https \"expr=%{HTTP_HOST} =~ m#^".preg_quote($h)."(:[0-9]+)?$#i\"\n";
        }
        $out .= "\tRequestHeader set X-Laneshift-Lane \"%{LANESHIFT_LANE}e\"\n\tRequestHeader set X-Laneshift-Request-Id \"%{UNIQUE_ID}e\"\n"
            ."\tHeader unset X-Laneshift-Lane\n\tHeader unset X-Laneshift-Cache-Tags\n\tHeader always set X-Laneshift-Lane \"%{LANESHIFT_LANE}e\"\n"
            ."\tRewriteEngine On\n";
        foreach (self::readOnly($map) as $lane) {
            // both header tables: successful responses and the rest
            foreach (['unset', 'always unset'] as $unset) {
                $out .= "\tHeader $unset Set-Cookie \"expr=reqenv('LANESHIFT_LANE') == '$lane'\"\n";
            }
        }
        // Forward the path as the client wrote it (%1): re-encoding the decoded one turns %252F into %2F and refuses %3F.
        $raw = "\tRewriteCond %{THE_REQUEST} \"^\\S+\\s+(?:https?://[^/?\\s]*)?(/[^?\\s]*)\"\n";
        $rule = fn (string $pattern, string $lane, string $flags = '') => $raw
            ."\tRewriteRule \"$pattern\" \"{$up[$lane]}%1\" [P,L,NE,{$flags}E=proxy-nocanon:1,E=LANESHIFT_LANE:$lane]\n";
        // first match wins, so auth comes before every lane rule
        $out .= $rule('(?s)^'.addcslashes(AuthPins::regex(), '"').'$', 'php', 'NC,');
        foreach (self::routes($map) as $r) {
            if (! empty($r['methods'])) {
                $out .= "\tRewriteCond %{REQUEST_METHOD} ^(".implode('|', array_map('strtoupper', $r['methods'])).")$\n";
            }
            $out .= $rule('(?s)^'.addcslashes(str_replace('\*', '.*', preg_quote($r['path'])), '"').'$', $r['lane']);
        }

        return $out.$rule('^', 'php')."</VirtualHost>\n";
    }

    /** The listen host to keep, or '' for every interface. */
    private static function host(string $listen): string
    {
        $at = strrpos($listen, ':');
        $host = $at === false ? '' : substr($listen, 0, $at);

        return in_array($host, ['0.0.0.0', '*'], true) ? '' : $host;
    }

    private static function address(string $listen): string
    {
        return (self::host($listen) ? self::host($listen).':' : '').self::port($listen);
    }

    private static function port(string $listen): string
    {
        return str_contains($listen, ':') ? substr($listen, strrpos($listen, ':') + 1) : $listen;
    }
}
