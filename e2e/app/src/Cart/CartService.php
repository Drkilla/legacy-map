<?php

namespace App\Cart;

use App\Entity\Order;
use App\Repository\OrderRepository;
use Sylius\Component\Order\Processor\OrderProcessorInterface;

final class CartService
{
    public function __construct(
        private OrderRepository $orders,
        private OrderProcessorInterface $orderProcessor,
    ) {
    }

    public function removeItem(int $orderId, int $itemId): Order
    {
        $order = $this->load($orderId);
        $order->removeItem($itemId);
        $this->orderProcessor->process($order);

        return $order;
    }

    public function recalculate(int $orderId): Order
    {
        $order = $this->load($orderId);
        $this->orderProcessor->process($order);

        return $order;
    }

    private function load(int $orderId): Order
    {
        $order = $this->orders->find($orderId);
        if (null === $order) {
            throw new \InvalidArgumentException(sprintf('Order %d not found', $orderId));
        }

        return $order;
    }
}
