<?php

namespace App\Security;

final class BadgeReader
{
    private const HOLDERS = [
        'RFID-04A1B2C3D4E5F6' => 'Jeanne Martin',
    ];

    public function identify(string $rfid, string $apiToken): ?string
    {
        if (!$this->isTokenValid($apiToken)) {
            return null;
        }

        return self::HOLDERS[$rfid] ?? null;
    }

    private function isTokenValid(string $apiToken): bool
    {
        return str_starts_with($apiToken, 'sk_live_');
    }
}
