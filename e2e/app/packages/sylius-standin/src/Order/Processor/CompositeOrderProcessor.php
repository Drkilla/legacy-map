<?php

namespace Sylius\Component\Order\Processor;

use Sylius\Component\Order\Model\OrderInterface;

final class CompositeOrderProcessor implements OrderProcessorInterface
{
    public function __construct(private iterable $processors)
    {
    }

    public function process(OrderInterface $order): void
    {
        foreach ($this->processors as $processor) {
            $processor->process($order);
        }
    }
}
