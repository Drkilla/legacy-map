<?php

namespace App\Repository;

use App\Entity\Order;
use App\Entity\OrderItem;

final class OrderRepository
{
    public function find(int $orderId): ?Order
    {
        if ($orderId < 1) {
            return null;
        }

        $order = new Order($orderId, sprintf('RFID-04A1B2C3D4%02d', $orderId));
        $order->addItem(new OrderItem(1, 'SKU-TENT', 12900, 1));
        $order->addItem(new OrderItem(2, 'SKU-LAMP', 2490, 2));
        $order->addItem(new OrderItem(3, 'SKU-GAS', 690, 4));

        return $order;
    }
}
