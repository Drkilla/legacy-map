<?php

namespace Sylius\Component\Order\Processor;

use Sylius\Component\Order\Model\OrderInterface;

interface OrderProcessorInterface
{
    public function process(OrderInterface $order): void;
}
