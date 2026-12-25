<?php

namespace App\OrderProcessing;

use Sylius\Component\Order\Model\OrderInterface;
use Sylius\Component\Order\Processor\OrderProcessorInterface;

final class LoyaltyPointsProcessor implements OrderProcessorInterface
{
    public function process(OrderInterface $order): void
    {
        if (!$order instanceof \App\Entity\Order) {
            return;
        }

        $order->setLoyaltyPoints($this->computePoints($order->getTotal()));
    }

    private function computePoints(int $total): int
    {
        return intdiv($total, 1000);
    }
}
