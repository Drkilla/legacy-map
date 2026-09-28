<?php

namespace App\Controller;

use App\Cart\CartService;
use Symfony\Component\HttpFoundation\JsonResponse;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Component\Routing\Attribute\Route;

final class CartController
{
    public function __construct(private CartService $cart)
    {
    }

    #[Route('/cart/{orderId}/items/{itemId}', name: 'cart_delete_item', methods: ['DELETE'])]
    public function deleteItem(int $orderId, int $itemId): JsonResponse
    {
        $order = $this->cart->removeItem($orderId, $itemId);

        return new JsonResponse([
            'order' => $order->getId(),
            'total' => $order->getTotal(),
            'items' => $order->getItems()->count(),
            'payment_state' => $order->getPaymentState(),
            'loyalty_points' => $order->getLoyaltyPoints(),
        ]);
    }

    #[Route('/ping', name: 'ping', methods: ['GET'])]
    public function ping(Request $request): JsonResponse
    {
        return new JsonResponse([
            'pong' => true,
            'pid' => getmypid(),
            'worker' => (bool) ($_SERVER['FRANKENPHP_WORKER'] ?? false),
            'seq' => $request->attributes->get('_audit_seq'),
            'xdebug_trace_file' => function_exists('xdebug_get_tracefile_name') ? xdebug_get_tracefile_name() : null,
        ]);
    }
}
