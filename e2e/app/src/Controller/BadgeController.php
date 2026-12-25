<?php

namespace App\Controller;

use App\Security\BadgeReader;
use Symfony\Component\HttpFoundation\JsonResponse;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Component\Routing\Attribute\Route;

final class BadgeController
{
    public function __construct(private BadgeReader $reader)
    {
    }

    #[Route('/api/badges/scan', name: 'badge_scan', methods: ['POST'])]
    public function scan(Request $request): JsonResponse
    {
        $payload = json_decode($request->getContent(), true) ?? [];
        $token = substr((string) $request->headers->get('Authorization'), 7);
        $holder = $this->reader->identify((string) ($payload['rfid'] ?? ''), $token);

        return new JsonResponse(['holder' => $holder]);
    }
}
