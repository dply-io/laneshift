<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        // The pipeline's shared trace: PHP, Rust and Go each append their own rows, so nobody rewrites a shared JSON blob.
        Schema::create('order_steps', function (Blueprint $table) {
            $table->id();
            $table->unsignedBigInteger('order_id');
            $table->string('key');            // packed | receipt | event | completed
            $table->string('lane');           // php | rust | go
            $table->string('title');
            $table->string('status');         // ok | failed
            $table->double('at_ms');
            $table->double('ms')->nullable();
            $table->text('data')->nullable();
            $table->unique(['order_id', 'key']); // a redelivered job replaces its step, it never adds a second one
        });
        // The demo's mail log: the Go worker writes the receipt here instead of sending an email.
        Schema::create('notifications', function (Blueprint $table) {
            $table->id();
            $table->unsignedBigInteger('order_id');
            $table->string('channel');
            $table->string('subject');
            $table->text('body');
            $table->string('created_at');
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('notifications');
        Schema::dropIfExists('order_steps');
    }
};
