<?php

namespace App\Http\Controllers;

use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Http;

/**
 * PHP as a Pusher-protocol *sender* (genuine signed POST /apps/{id}/events) to the rust or go lane's built-in receiver.
 * PHP has no WebSocket server, so it never receives; browsers attach to the receiver lane. No pusher SDK is installed,
 * so the signing (ARCHITECTURE.md §28) is written out here.
 */
class LaneBroadcastController extends Controller
{
    /** receiver lane => its Pusher app id (key is shared; the secret is derived from APP_KEY, see secret()). */
    private const APPS = ['rust' => 'laneshift-demo', 'go' => 'laneshift-demo-go', 'node' => 'laneshift-demo-node'];

    private const KEY = 'laneshift-key';

    private function out(array $d, int $code = 200): JsonResponse
    {
        return response()->json(['lane' => 'php'] + $d, $code, [], JSON_UNESCAPED_SLASHES);
    }

    /** hex(hmac_sha256(raw APP_KEY, "laneshift-demo-broadcast")): the same value the rust and go receivers derive. */
    private function secret(): string
    {
        $k = (string) config('app.key');
        $raw = str_starts_with($k, 'base64:') ? (base64_decode(substr($k, 7), true) ?: '') : $k;

        return hash_hmac('sha256', 'laneshift-demo-broadcast', $raw);
    }

    private function receiver(Request $request): ?string
    {
        $r = (string) ($request->input('receiver') ?: 'rust');

        return isset(self::APPS[$r]) ? $r : null;
    }

    private function baseUrl(string $recv): string
    {
        return rtrim(config("laneshift.lanes.$recv.url"), '/');
    }

    /** The receiver's last log entry (its own record of what it verified), fetched from the lane itself. */
    private function receiverLog(string $recv): array
    {
        try {
            return Http::timeout(3)->get($this->baseUrl($recv)."/lane/$recv/broadcast/log")->json() ?? [];
        } catch (\Throwable) {
            return [];
        }
    }

    public function send(Request $request): JsonResponse
    {
        if (! Auth::check()) {
            return $this->out(['error' => 'log in first (demo@example.com / password), then reload'], 401);
        }
        if (! ($recv = $this->receiver($request))) {
            return $this->out(['error' => 'receiver must be rust or go (php has no WebSocket server)'], 422);
        }
        $channel = (string) $request->input('channel');
        $event = (string) $request->input('event');
        if ($channel === '' || $event === '') {
            return $this->out(['error' => 'send {channel, event, message, socket_id, receiver}'], 422);
        }
        if (! str_starts_with(preg_replace('/^(private-encrypted-|private-|presence-)/', '', $channel), 'demo.')) {
            return $this->out(['error' => 'the demo only broadcasts on demo.* channels'], 403);
        }
        $data = ['message' => (string) $request->input('message'), 'from' => 'php', 'user_id' => Auth::id()];
        $payload = ['name' => $event, 'data' => json_encode($data), 'channel' => $channel];
        if ($sid = (string) $request->input('socket_id')) {
            $payload['socket_id'] = $sid;
        }
        $body = json_encode($payload);
        $path = '/apps/'.self::APPS[$recv].'/events';
        $params = ['auth_key' => self::KEY, 'auth_timestamp' => (string) time(), 'auth_version' => '1.0', 'body_md5' => md5($body)];
        $query = urldecode(http_build_query($params));
        $stringToSign = "POST\n$path\n$query";
        $sig = hash_hmac('sha256', $stringToSign, $this->secret());
        $url = $this->baseUrl($recv)."$path?$query&auth_signature=$sig";
        $request_ = ['method' => 'POST', 'url' => $url, 'body' => $body, 'body_md5' => $params['body_md5'], 'string_to_sign' => $stringToSign, 'auth_signature' => $sig];
        $receiver = "the $recv lane's built-in Pusher-protocol receiver";

        $t0 = microtime(true);
        try {
            $resp = Http::withBody($body, 'application/json')->timeout(5)->post($url);
        } catch (\Throwable $e) {
            return $this->out(['error' => $e->getMessage(), 'request' => $request_, 'receiver' => $receiver, 'receiver_lane' => $recv], 502);
        }
        $ms = (microtime(true) - $t0) * 1000;
        $log = $this->receiverLog($recv)['requests'] ?? [];
        $out = ['receiver' => $receiver, 'receiver_lane' => $recv, 'request' => $request_,
            'response' => $resp->json() ?? $resp->body(), 'ms' => $ms, 'delivery' => $log ? end($log) : null];

        return $this->out($out, $resp->successful() ? 200 : 502);
    }

    /** What Laravel's /broadcasting/auth does: sign the socket's subscription for the receiver lane the browser is attached to. */
    public function auth(Request $request): JsonResponse
    {
        if (! Auth::check()) {
            return $this->out(['error' => 'log in first (demo@example.com / password), then reload'], 401);
        }
        if (! $this->receiver($request)) {
            return $this->out(['error' => 'receiver must be rust or go'], 422);
        }
        $ch = (string) $request->input('channel_name');
        $sid = (string) $request->input('socket_id');
        if (! str_starts_with($ch, 'private-demo.') && ! str_starts_with($ch, 'presence-demo.')) {
            return $this->out(['error' => 'only private-demo.* and presence-demo.* channels are authorized here'], 403);
        }
        if (! preg_match('/^\d+\.\d+$/', $sid)) {
            return $this->out(['error' => 'socket_id must look like 123.456'], 422);
        }
        $sign = fn (string $s) => self::KEY.':'.hash_hmac('sha256', $s, $this->secret());
        if (str_starts_with($ch, 'presence-')) {
            $cd = json_encode(['user_id' => (string) Auth::id(), 'user_info' => ['name' => Auth::user()->name]]);

            return $this->out(['auth' => $sign("$sid:$ch:$cd"), 'channel_data' => $cd]);
        }

        return $this->out(['auth' => $sign("$sid:$ch")]);
    }

    /** The receiver's own log of what it verified (php keeps none: it only sends). */
    public function log(Request $request): JsonResponse
    {
        if (! ($recv = $this->receiver($request))) {
            return $this->out(['error' => 'receiver must be rust or go'], 422);
        }
        $l = $this->receiverLog($recv);

        return $this->out(['receiver_lane' => $recv, 'requests' => $l['requests'] ?? [], 'sockets' => $l['sockets'] ?? 0]);
    }
}
