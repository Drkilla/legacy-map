<?php

namespace Sylius\Component\Core\OrderProcessing;

use Sylius\Component\Order\Model\OrderInterface;
use Sylius\Component\Order\Processor\OrderProcessorInterface;

final class OrderPaymentProcessor implements OrderProcessorInterface
{
    public function process(OrderInterface $order): void
    {
        $total = $order->getTotal();
        $itemCount = $order->getItems()->count();

        if (0 === $itemCount || 0 === $total) {
            $order->setPaymentState('cart');

            return;
        }

        $order->setPaymentState($this->resolveState($total));
    }

    private function resolveState(int $total): string
    {
        return $total > 100000 ? 'awaiting_manual_review' : 'awaiting_payment';
    }
}
